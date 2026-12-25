package mcpbridge

// file_url.go 解决 Docker 浏览器容器打不开宿主 file:///<盘符>/... 的问题（2026-12-25 实测）。
//
// 现场现象：Agent 在 Windows 下很自然地拼出 file:///D:/WebData/.../index.html 交给
// ui_preview__browser_navigate，结果容器内是 Linux 文件系统，报 net::ERR_FILE_NOT_FOUND，
// Agent 随后误判「游戏路径不存在」，浪费多轮去起本地服务器（又被长驻服务守卫拦）。
//
// 换算规则：本次调用若走默认容器（/workspace 挂载 b.workDir）或异目录容器（/workspace
// 挂载当前 ctx 工作目录），只要把 URL 里的宿主盘符路径映射到对应挂载根下，就改写成
// file:///workspace/<相对路径>。路径不在挂载根内时原样保留（不瞎映射）。

import (
	"context"
	"fmt"
	"strings"

	"github.com/blockmemory/agent/backend/internal/domain/tool"
)

// mountRootForWorkDir 根据 sessionFor 的选容器口径返回 /workspace 的宿主挂载根。
func (b *Bridge) mountRootForWorkDir(ctxWorkDir string) string {
	if b.settings.Transport == "docker" && b.perWorkDir && b.perWorkDirSession() {
		if strings.TrimSpace(ctxWorkDir) != "" && normalizeMountPath(ctxWorkDir) != normalizeMountPath(b.workDir) {
			return strings.TrimRight(strings.ReplaceAll(ctxWorkDir, "\\", "/"), "/")
		}
	}
	return strings.TrimRight(strings.ReplaceAll(b.workDir, "\\", "/"), "/")
}

// rewriteDockerFileURL 把宿主 Windows file:///D:/... 换算为容器内 file:///workspace/...。
// 返回新 url 与是否换算。
func rewriteDockerFileURL(rawURL, mountRoot string) (string, bool) {
	if mountRoot == "" || !strings.HasPrefix(strings.ToLower(rawURL), "file:///") {
		return rawURL, false
	}
	rest := strings.ReplaceAll(rawURL[len("file:///"):], "\\", "/")
	if len(rest) < 3 || rest[1] != ':' || !isASCIILetter(rest[0]) {
		return rawURL, false // 不是 Windows 盘符路径
	}
	rootClean := strings.TrimRight(strings.ReplaceAll(mountRoot, "\\", "/"), "/")
	lowRest := strings.ToLower(rest)
	lowRoot := strings.ToLower(rootClean)
	if !strings.HasPrefix(lowRest, lowRoot) {
		return rawURL, false
	}
	// 边界校验：挂载根后是 '/' 或恰好相等，防止 /foo/bar 误匹配 /foo/bar2。
	if len(lowRest) > len(lowRoot) && lowRest[len(lowRoot)] != '/' {
		return rawURL, false
	}
	rel := strings.TrimPrefix(rest[len(rootClean):], "/")
	if rel == "" {
		return "file:///workspace", true
	}
	return fmt.Sprintf("file:///workspace/%s", rel), true
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// maybeRewriteDockerURL 针对 docker 浏览器 navigate 的 file:// URL 自动映射；
// 返回 (传给远端的 args 副本, 改写说明，空串表示未改写)。
func (b *Bridge) maybeRewriteDockerURL(ctx context.Context, toolName string, args map[string]any) (map[string]any, string) {
	if b.settings.Transport != "docker" || args == nil || !strings.Contains(toolName, "navigate") {
		return args, ""
	}
	raw, ok := args["url"].(string)
	if !ok || raw == "" {
		return args, ""
	}
	mountRoot := b.mountRootForWorkDir(tool.WorkDirFromContext(ctx))
	next, ok := rewriteDockerFileURL(raw, mountRoot)
	if !ok || next == raw {
		return args, ""
	}
	cp := make(map[string]any, len(args)+1)
	for k, v := range args {
		cp[k] = v
	}
	cp["url"] = next
	return cp, fmt.Sprintf("（路径已自动换算：宿主 %s → 容器 %s；容器内 /workspace 对应宿主 %s）", raw, next, mountRoot)
}
