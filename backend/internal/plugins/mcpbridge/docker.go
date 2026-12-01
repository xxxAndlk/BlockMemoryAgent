// docker.go 实现 docker 传输的两种容器形态：
//   - legacy（shared=false）：`docker run -i --rm`，容器生命周期 = 会话生命周期，
//     停止时显式 `docker rm -f`（Windows 下 kill CLI 不转发信号）；
//   - shared（shared=true）：`docker run -d` 常驻 keeper 容器（容器内无 MCP 业务
//     进程），每个会话经 `docker exec -i` 在容器内起独立 MCP server 进程做 stdio
//     桥接。Stop 只断本会话不回收容器。带 ${WORKDIR} 卷的插件按**会话工作目录**
//     分容器（容器名带目录哈希，见 dockerSharedContainerName），异目录会话各用各的；
//     不带该卷的插件全局一个容器。
//
// 生命周期要点（两种形态共用）：
//   - legacy 容器名带进程号后缀、shared 容器名带 workdir 哈希后缀（仅带
//     ${WORKDIR} 卷的插件），见各自函数注释；
//   - 启动前 best-effort `docker rm -f` 同名容器，防上次崩溃残留导致 name 冲突；
//   - 只经 -e KEY=VALUE 显式传递 settings.env，不继承宿主全部环境。
package mcpbridge

import (
	"context"
	"fmt"
	"hash/fnv"
	"log/slog"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// dockerContainerName 由插件 id 派生容器名（docker 仅允许 [a-zA-Z0-9_.-]，
// bundle 插件 id 形如 bundle/<dir>/<server> 含 /，需净化）。
// 追加进程号后缀：tui.exe 与 headless 后端是同机两个独立 BMA 实例（各自经
// bootstrap 装配自己的插件管理器），固定容器名会导致两边重启清场时互相
// docker rm -f 对方的容器（实测表现为秒级重连 churn）。带后缀后各实例只
// 管理自己的容器；代价是进程被强杀时会残留带旧 pid 的孤儿容器，需手动清理
//（docker ps -a --filter name=bma-plugin-）。
func dockerContainerName(pluginID string) string {
	var sb strings.Builder
	sb.WriteString("bma-plugin-")
	for _, r := range pluginID {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '_', r == '.', r == '-':
			sb.WriteRune(r)
		default:
			sb.WriteByte('-')
		}
	}
	fmt.Fprintf(&sb, "-%d", os.Getpid())
	return sb.String()
}

// dockerRunArgs 构造 `docker run` 参数（不含 "docker" 本身）。
func dockerRunArgs(pluginID string, s Settings) (name string, args []string) {
	name = dockerContainerName(pluginID)
	args = []string{"run", "-i", "--rm", "--name", name}
	// 容器内访问宿主服务（发布在宿主 localhost 上的服务经 host.docker.internal 可达）。
	args = append(args, "--add-host", "host.docker.internal:host-gateway")
	// compose 标签归组：让 Docker Desktop 把后端拉起的容器归入 bma 项目组。
	args = append(args, composeLabels(pluginID)...)
	for _, p := range s.Ports {
		args = append(args, "-p", p)
	}
	for _, v := range s.Volumes {
		args = append(args, "-v", v)
	}
	keys := make([]string, 0, len(s.Env))
	for k := range s.Env {
		keys = append(keys, k)
	}
	// map 迭代顺序不稳定，排序保证 args 可重现（便于测试与排障）。
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "-e", k+"="+s.Env[k])
	}
	args = append(args, s.Image)
	args = append(args, s.Args...)
	return name, args
}

// dockerSharedContainerName 共享容器名：确定性（bma-plugin-<id>[-<workdir 哈希 8 位>]）。
//
// 带 ${WORKDIR} 卷的插件（ui_preview/ui_design/computer_use）按**工作目录分容器**：
// 容器卷在创建时固定，全局共用一个容器会让异目录会话的 /workspace 指向别人的项目——
// 产物落错目录（Agent 在自己目录里找不到截图，反复"排查同步"死循环）、file:// 读到
// 错项目的文件（2026-09-17 实证：chess 会话的截图全落进启动目录 D:\data\bma）。
// 不带该占位符的插件（web_search 等）仍用全局单容器，避免无谓的容器膨胀。
func dockerSharedContainerName(pluginID, workDir string) string {
	var sb strings.Builder
	sb.WriteString("bma-plugin-")
	for _, r := range pluginID {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '_', r == '.', r == '-':
			sb.WriteRune(r)
		default:
			sb.WriteByte('-')
		}
	}
	if workDir != "" {
		h := fnv.New32a()
		_, _ = h.Write([]byte(normalizeMountPath(workDir)))
		fmt.Fprintf(&sb, "-%08x", h.Sum32())
	}
	return sb.String()
}

// composeLabels 返回 compose 归组标签参数：Docker Desktop 据此把后端拉起的
// 容器归入 bma 项目组（service 取插件 id，便于按插件辨认）。
func composeLabels(pluginID string) []string {
	return []string{
		"--label", "com.docker.compose.project=bma",
		"--label", "com.docker.compose.service=" + pluginID,
	}
}

// dockerRunArgsShared 构造 shared 模式 `docker run -d` 参数（不含 "docker" 本身）：
// 常驻 keeper 容器（--entrypoint 覆盖，缺省 sleep infinity，容器内无常驻业务进程，
// MCP server 全部由 exec 按会话拉起），无 --rm/-i，settings.Args 不追加
//（那是 exec 会话的 MCP server 参数，见 dockerExecArgs）。
func dockerRunArgsShared(pluginID, name string, s Settings, volumes []string) []string {
	args := []string{"run", "-d", "--name", name}
	args = append(args, "--add-host", "host.docker.internal:host-gateway")
	args = append(args, composeLabels(pluginID)...)
	for _, p := range s.Ports {
		args = append(args, "-p", p)
	}
	for _, v := range volumes {
		args = append(args, "-v", v)
	}
	keys := make([]string, 0, len(s.Env)+len(s.ContainerEnv))
	for k := range s.Env {
		keys = append(keys, k)
	}
	for k := range s.ContainerEnv {
		if _, ok := s.Env[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		if v, ok := s.Env[k]; ok {
			args = append(args, "-e", k+"="+v)
			continue
		}
		args = append(args, "-e", k+"="+s.ContainerEnv[k])
	}
	entrypoint := s.ContainerEntrypoint
	if len(entrypoint) == 0 {
		entrypoint = []string{"sleep", "infinity"}
	}
	// docker --entrypoint 只接受单值：首字段作 entrypoint，其余作镜像后参数。
	args = append(args, "--entrypoint", entrypoint[0])
	args = append(args, s.Image)
	args = append(args, entrypoint[1:]...)
	return args
}

// dockerExecArgs 构造 shared 模式会话的 `docker exec` 参数（不含 "docker" 本身）：
// 每个客户端会话在容器内起独立 MCP server 进程；settings.Args 附加在
// exec_command 之后（对齐 docker run 时 CMD 追加在 ENTRYPOINT 后的语义）。
func dockerExecArgs(container string, s Settings) []string {
	argv := append([]string{"exec", "-i", container}, s.ExecCommand...)
	return append(argv, s.Args...)
}

// dockerKeeperState keeper 容器现状（用于判断能否复用）。
type dockerKeeperState struct {
	Running bool
	// ImageID 容器实际使用的镜像 ID（sha256:…）。镜像被删/重打 tag 后仍返回
	// 容器创建时记录的 ID，据此可识别"引用已消失镜像"的僵尸 keeper。
	ImageID string
	// Image 创建容器时的镜像引用（tag 字符串，仅用于日志）。
	Image string
}

// dockerInspectRunning 查询 keeper 容器运行状态与镜像；容器不存在/查询失败返回零值。
func dockerInspectRunning(logger *slog.Logger, name string) dockerKeeperState {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", "inspect", "-f",
		"{{.State.Running}} {{.Image}} {{.Config.Image}}", name).Output()
	if err != nil {
		// 容器不存在是常态（首次启动），不算错误。
		logger.Debug("docker inspect", "container", name, "err", err)
		return dockerKeeperState{}
	}
	return parseDockerKeeperState(string(out))
}

// parseDockerKeeperState 解析 `docker inspect -f '{{.State.Running}} {{.Image}} {{.Config.Image}}'` 输出。
func parseDockerKeeperState(out string) dockerKeeperState {
	fields := strings.Fields(strings.TrimSpace(out))
	if len(fields) != 3 {
		return dockerKeeperState{}
	}
	return dockerKeeperState{Running: fields[0] == "true", ImageID: fields[1], Image: fields[2]}
}

// dockerTagImageID 返回本地 tag 当前指向的镜像 ID（tag 不存在/查询失败返回空）。
// keepers 复用判定必须比镜像 ID 而不是 tag 字符串：镜像重建后同名 tag 指向新镜像，
// 只比字符串会让 keeper 永远跑旧代码（2026-10-30 实测两个 keeper 引用的镜像已被删）。
func dockerTagImageID(ctx context.Context, image string) string {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "docker", "image", "inspect", "-f", "{{.Id}}", image).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// shortImageID 截短 sha256 便于日志阅读。
func shortImageID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// warnMountMismatch 复用共享容器时校验挂载源与预期工作目录一致性：不一致只告警
// 不重建（重建会杀掉其他实例的 exec 会话）。按目录分容器（见 dockerSharedContainerName）
// 后正常不再触发；留着兜"容器名哈希碰撞/被人手动改挂载"这类异常，是排查线索。
func (b *Bridge) warnMountMismatch(container, workDir string) {
	if workDir == "" {
		return
	}
	srcs, ok := dockerInspectMountSources(b.logger, container)
	if !ok || len(srcs) == 0 {
		return
	}
	want := normalizeMountPath(workDir)
	for _, s := range srcs {
		if normalizeMountPath(s) == want {
			return
		}
	}
	b.logger.Warn("共享容器挂载目录与预期工作目录不一致（工具产物将落容器实际挂载的目录）",
		"plugin", b.id, "container", container, "mounted", srcs, "want_workdir", workDir)
}

// dockerInspectMountSources 返回容器全部挂载的宿主侧源路径（bind 与命名卷均含）。
func dockerInspectMountSources(logger *slog.Logger, name string) ([]string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", "inspect", "-f",
		`{{range .Mounts}}{{.Source}}|{{.Destination}}{{"\n"}}{{end}}`, name).Output()
	if err != nil {
		logger.Debug("docker inspect mounts", "container", name, "err", err)
		return nil, false
	}
	return parseDockerMountSources(string(out)), true
}

// parseDockerMountSources 解析 dockerInspectMountSources 的 `src|dst` 行输出。
func parseDockerMountSources(out string) []string {
	var srcs []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if i := strings.IndexByte(line, '|'); i > 0 {
			if s := strings.TrimSpace(line[:i]); s != "" {
				srcs = append(srcs, s)
			}
		}
	}
	return srcs
}

// normalizeMountPath 归一 Windows/Linux 路径用于比较与容器名哈希
//（反斜杠转斜杠 + 小写 + 去尾分隔符）：`D:\a\` 与 `d:/a` 必须归一，否则同一目录
// 会算出两个容器名、挂载一致性校验也会误报。
func normalizeMountPath(p string) string {
	return strings.TrimRight(strings.ToLower(strings.ReplaceAll(p, "\\", "/")), "/")
}

// ensureSharedContainer 确保共享容器在运行且镜像匹配。
// 容器不在/已停止 → rm 残留后 `docker run -d` 重建；镜像不匹配 → 重建，
// 判定口径是**镜像 ID**：镜像重建（同名 tag 重打）后 keeper 引用的仍是旧 ID，
// 只比 tag 字符串会一直复用旧容器（工具行为与配置都是旧的）。
// 本地没有该 tag 的镜像时（未构建）保留既有 keeper：重建必然失败，让后续
// docker exec 报错比直接拒绝更能说明问题；tag 恢复后下一次调用自动对齐。
// 并发竞态：另一实例同时重建撞名失败时重新 inspect，running 且镜像一致即放行。
// `docker run -d` 单独包 60s 超时：Docker Desktop 卡死时不无限挂起预热。
func (b *Bridge) ensureSharedContainer(ctx context.Context, container, workDir string, volumes []string) error {
	state := dockerInspectRunning(b.logger, container)
	wantID := dockerTagImageID(ctx, b.settings.Image)
	if state.Running {
		if wantID == "" || state.ImageID == wantID {
			b.warnMountMismatch(container, workDir)
			return nil
		}
		b.logger.Warn("共享容器镜像已更新，重建 keeper", "plugin", b.id, "container", container,
			"running_image_id", shortImageID(state.ImageID), "want_image_id", shortImageID(wantID),
			"image", b.settings.Image)
	}
	removeDockerContainer(b.logger, container)
	args := dockerRunArgsShared(b.id, container, b.settings, volumes)
	runCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	out, err := exec.CommandContext(runCtx, "docker", args...).CombinedOutput()
	cancel()
	if err != nil {
		if st := dockerInspectRunning(b.logger, container); st.Running && (wantID == "" || st.ImageID == wantID) {
			b.logger.Info("共享容器已被并发实例创建，复用", "plugin", b.id, "container", container)
			return nil
		}
		return fmt.Errorf("mcp docker run -d %q: %w (%s)", b.settings.Image, err, strings.TrimSpace(string(out)))
	}
	b.logger.Info("共享容器已启动", "plugin", b.id, "container", container, "workdir", workDir)
	return nil
}

// newSharedDockerTransport 确保共享 keeper 容器在运行，然后 `docker exec -i` 在
// 容器内起本会话独立的 MCP server 进程并返回 stdio 桥接传输。
// exec CLI 退出只结束本会话，容器（其他实例的会话）不受影响。
// container/volumes 由调用方按工作目录给出（见 bridge.sessionFor）：默认会话用启动
// 目录，异目录会话各自落在自己的容器与卷上。
func (b *Bridge) newSharedDockerTransport(ctx context.Context, container, workDir string, volumes []string) (mcp.Transport, *exec.Cmd, error) {
	if err := b.ensureSharedContainer(ctx, container, workDir, volumes); err != nil {
		return nil, nil, err
	}
	args := dockerExecArgs(container, b.settings)
	cmd := exec.CommandContext(ctx, "docker", args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, fmt.Errorf("mcp docker exec stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, fmt.Errorf("mcp docker exec stdout: %w", err)
	}
	cmd.Stderr = &stderrWriter{logger: b.logger, id: b.id}
	if err := cmd.Start(); err != nil {
		return nil, nil, fmt.Errorf("mcp docker exec %q: %w", strings.Join(b.settings.ExecCommand, " "), err)
	}
	return &mcp.IOTransport{Reader: stdout, Writer: stdin}, cmd, nil
}

// newDockerTransport 启动 docker 容器并返回 stdio 桥接传输：
// shared 模式走常驻 keeper 容器 + exec 会话（见 newSharedDockerTransport）；
// legacy 模式 `docker run -i --rm` 容器即会话。
func (b *Bridge) newDockerTransport(ctx context.Context, container, workDir string, volumes []string) (mcp.Transport, *exec.Cmd, error) {
	if b.settings.Shared {
		return b.newSharedDockerTransport(ctx, container, workDir, volumes)
	}
	name, args := dockerRunArgs(b.id, b.settings)
	// 上次异常退出可能残留同名容器（--rm 在 CLI 被 kill 时不生效），先清场。
	removeDockerContainer(b.logger, name)

	cmd := exec.CommandContext(ctx, "docker", args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, fmt.Errorf("mcp docker stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, fmt.Errorf("mcp docker stdout: %w", err)
	}
	cmd.Stderr = &stderrWriter{logger: b.logger, id: b.id}
	if err := cmd.Start(); err != nil {
		return nil, nil, fmt.Errorf("mcp docker run %q: %w", b.settings.Image, err)
	}
	return &mcp.IOTransport{Reader: stdout, Writer: stdin}, cmd, nil
}

// removeDockerContainer best-effort 删除容器（不存在/失败均静默，仅记 debug 日志）。
func removeDockerContainer(logger *slog.Logger, name string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "docker", "rm", "-f", name).CombinedOutput(); err != nil {
		// 容器不存在是常态（首次启动/已被 --rm 回收），不算错误。
		logger.Debug("docker rm -f", "container", name, "output", strings.TrimSpace(string(out)))
	}
}
