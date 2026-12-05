package bootstrap

import (
	"fmt"           // 错误包装
	"os"            // 目录创建
	"path/filepath" // 路径拼接与绝对判定
	"strings"       // 配置值去空白

	"github.com/blockmemory/agent/backend/internal/config" // config.HomeDir 安装目录解析
)

// DefaultWorkersRootName 专用区默认目录名（相对安装目录）。
const DefaultWorkersRootName = "workers"

// resolveWorkersRoot 解析 config agent.workers_root → Worker 工作目录专用区的绝对路径。
//
// 与 resolveDefaultWorkDir 的差别只有一条，但是关键的一条：
// **空值不回落进程 cwd，而是回落 <BMA_HOME>/workers**。
//
// 理由：default_workdir 是"用户随手开的会话"的落盘根，沿用老行为（cwd）不破坏
// 既有安装；workers_root 是**程序自己的专用区**，绝不能跟着服务启动目录跑——
// 从安装目录启动和从 D:\ 启动会得到两个不同的区，Worker 找不回自己的目录。
//
// 语义：
//   - 空（含纯空白）→ <BMA_HOME>/workers；
//   - 绝对路径 → 清洗后原样使用；
//   - 相对路径 → 拼到安装目录（BMA_HOME）下。
//
// 解析成功即 MkdirAll：专用区是 create_worker 建目录的父目录，建不出必须在启动期
// 硬失败，否则错误要拖到第一次派工时才暴露（与 resolveDefaultWorkDir 同一口径）。
//
// 返回：
//   - string：绝对路径（恒非空，除非 BMA_HOME 不可解析且配置也为空——那种情况回错误）。
//   - error：安装目录无法解析或目录创建失败。
func resolveWorkersRoot(value string) (string, error) {
	v := strings.TrimSpace(value)
	home, err := config.HomeDir()
	if err != nil {
		// 配置了绝对路径时不必依赖 BMA_HOME，所以只在需要它时才判失败。
		if v != "" && filepath.IsAbs(v) {
			return ensureWorkersDir(filepath.Clean(v))
		}
		return "", fmt.Errorf("resolve agent.workers_root %q: %w", v, err)
	}
	dir := v
	if dir == "" {
		dir = DefaultWorkersRootName
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(home, dir)
	}
	return ensureWorkersDir(filepath.Clean(dir))
}

// ensureWorkersDir 建目录并返回绝对路径；建不出即错误（不静默回落别处）。
func ensureWorkersDir(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create agent.workers_root %s: %w", dir, err)
	}
	return dir, nil
}
