package agent

// react_agent_artifacts_test.go 工具可视成果随 run 上交（2026-12-19）。
//
// ShowArtifact 的 Result.Artifacts 以前只写 session_events（且 Worker 跑在路由
// 会话收口后时会被 handleToolEvent 丢弃），工单回执拿不到。现在改走 ToolResult →
// ReactResult 的内存通道，这里守合并规则：同路径最新覆盖、超限丢最旧、空路径不入。

import (
	"testing"

	"github.com/blockmemory/agent/backend/internal/domain/tool"
)

func TestMergeRunArtifacts(t *testing.T) {
	var got []tool.Artifact
	got = mergeRunArtifacts(got, []tool.Artifact{
		{Kind: "image", Path: ".bma/images/a.png", Title: "旧"},
		{Kind: "image", Path: "  "}, // 空路径丢弃
	})
	got = mergeRunArtifacts(got, []tool.Artifact{
		{Kind: "image", Path: ".bma/images/a.png", Title: "新"},
		{Kind: "video", Path: ".bma/videos/b.mp4"},
	})
	if len(got) != 2 {
		t.Fatalf("应保留 2 个（a 去重、b 新增），got %+v", got)
	}
	if got[0].Path != ".bma/images/a.png" || got[0].Title != "新" {
		t.Errorf("同路径应以后一次为准，got %+v", got[0])
	}
	if got[1].Path != ".bma/videos/b.mp4" {
		t.Errorf("新路径应追加，got %+v", got[1])
	}
}

func TestMergeRunArtifactsCap(t *testing.T) {
	var got []tool.Artifact
	for i := 0; i < runArtifactsMax+3; i++ {
		got = mergeRunArtifacts(got, []tool.Artifact{{
			Kind: "image",
			Path: string(rune('a'+i)) + ".png",
		}})
	}
	if len(got) != runArtifactsMax {
		t.Fatalf("应截到 %d，got %d", runArtifactsMax, len(got))
	}
	// 丢最旧：第一个 a.png 应不在，最后一个是后加的。
	if got[0].Path == "a.png" {
		t.Errorf("超限应丢最旧，got %+v", got)
	}
	if got[len(got)-1].Path != string(rune('a'+runArtifactsMax+2))+".png" {
		t.Errorf("最新应保留在末尾，got %+v", got)
	}
}
