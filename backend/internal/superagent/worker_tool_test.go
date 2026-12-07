package superagent

// worker_tool_test.go create_worker（S1，2026-12-06）。
//
// 这个工具改的是**名册与目录**：它能造人、能建目录，但**不能**给自己扩权
// （工具面里出现派发类工具必须拒），也不能把目录建到专用区外面（slug 注入）。

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/blockmemory/agent/backend/internal/bot"
	"github.com/blockmemory/agent/backend/internal/store"
)

// newWorkerDeps 造一份全内存的 WorkerToolDeps（不碰 DB）。
func newWorkerDeps(t *testing.T, root string) (*WorkerToolDeps, *[]bot.BotSpec) {
	t.Helper()
	created := new([]bot.BotSpec)
	existing := map[string]bot.BotSpec{
		"bot_backend": {ID: "bot_backend", Name: "后端工程师", Duties: "服务端", Enabled: true},
	}
	return &WorkerToolDeps{
		Owner:       "u1",
		WorkersRoot: root,
		BotLookup: func(_ context.Context, id string) (store.BotRow, bool, error) {
			s, ok := existing[id]
			return store.BotRow{ID: s.ID, Name: s.Name}, ok, nil
		},
		BotCreate: func(_ context.Context, spec bot.BotSpec) error {
			*created = append(*created, spec)
			existing[spec.ID] = spec
			return nil
		},
		DirUpsert: func(_ context.Context, row store.WorkerDirRow) (*store.WorkerDirRow, error) {
			return &row, nil
		},
	}, created
}

// TestCreateWorkerMakesDir 按 <root>/<bot_id>/<slug> 建目录。
func TestCreateWorkerMakesDir(t *testing.T) {
	root := t.TempDir()
	deps, created := newWorkerDeps(t, root)
	tl := &createWorkerTool{deps: deps}

	res := tl.Execute(context.Background(), map[string]any{
		"name": "前端工程师", "duties": "写界面", "needs_workdir": true,
		"project_slug": "web-console",
		"tools":        []any{"ReadFile", "WriteFile", "RunCommand"},
	})
	if !res.Success {
		t.Fatalf("create_worker 应成功: %s", res.Error)
	}
	if len(*created) != 1 {
		t.Fatalf("应新建 1 个 Bot，got %d", len(*created))
	}
	spec := (*created)[0]
	want := filepath.Join(root, sanitizePathSegment(spec.ID), "web-console")
	if st, err := os.Stat(want); err != nil || !st.IsDir() {
		t.Fatalf("目录应建在 %s: %v", want, err)
	}
	if !strings.Contains(res.Output, "web-console") {
		t.Errorf("输出应包含 work_dir: %s", res.Output)
	}
}

// TestCreateWorkerNoDirWhenNotNeeded needs_workdir=false 时不建目录（返回空串）。
func TestCreateWorkerNoDirWhenNotNeeded(t *testing.T) {
	root := t.TempDir()
	deps, _ := newWorkerDeps(t, root)
	tl := &createWorkerTool{deps: deps}

	res := tl.Execute(context.Background(), map[string]any{
		"name": "微信群监听", "duties": "监听群消息并上报", "needs_workdir": false,
		"tools": []any{"ask_user", "send_message"},
	})
	if !res.Success {
		t.Fatalf("create_worker 应成功: %s", res.Error)
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 0 {
		t.Errorf("不需要目录时不该建任何东西，got %d 个条目", len(entries))
	}
}

// TestCreateWorkerRejectsUnsafeSlug slug 注入一律拒（不建目录、不落库）。
// 这条防的是 "create_worker(project_slug='../../etc')" 把目录建到专用区外面。
func TestCreateWorkerRejectsUnsafeSlug(t *testing.T) {
	root := t.TempDir()
	deps, created := newWorkerDeps(t, root)
	tl := &createWorkerTool{deps: deps}

	for _, bad := range []string{
		"../../etc", `..\..\windows`, "C:\\Windows", "/abs/path",
		"has space", "UPPER", ".hidden", "a/b", "", "-leading",
	} {
		res := tl.Execute(context.Background(), map[string]any{
			"name": "x", "duties": "y", "tools": []any{"ReadFile"},
			"needs_workdir": true, "project_slug": bad,
		})
		if res.Success {
			t.Errorf("slug %q 应被拒绝，但建出来了", bad)
		}
	}
	if len(*created) != 0 {
		t.Errorf("slug 被拒时不该落 Bot，got %d", len(*created))
	}
	// 专用区根下不能出现任何东西（尤其不能跑到它的父目录去）。
	entries, _ := os.ReadDir(root)
	if len(entries) != 0 {
		t.Errorf("非法 slug 不该建出任何目录，got %d", len(entries))
	}
}

// TestCreateWorkerRejectsDispatchTools Worker 不派兵：工具面含派发类必须拒。
// 这是防 Router "造一个带 call_sub_agent 的 Worker 来绕过边界"。
func TestCreateWorkerRejectsDispatchTools(t *testing.T) {
	root := t.TempDir()
	deps, created := newWorkerDeps(t, root)
	tl := &createWorkerTool{deps: deps}

	for _, bad := range []string{"call_sub_agent", "call_sub_agents", "map_sub_agents"} {
		res := tl.Execute(context.Background(), map[string]any{
			"name": "x", "duties": "y", "tools": []any{bad},
		})
		if res.Success {
			t.Errorf("工具面含 %s 应被拒绝", bad)
		}
		if !strings.Contains(res.Error, "不派兵") {
			t.Errorf("%s 的拒绝理由应说明 Worker 不派兵，got %q", bad, res.Error)
		}
	}
	if len(*created) != 0 {
		t.Errorf("被拒时不该落 Bot，got %d", len(*created))
	}
}

// TestCreateWorkerRequiresDuties duties 为空必须拒 —— 职责为空会让它在长循环里漂移。
func TestCreateWorkerRequiresDuties(t *testing.T) {
	root := t.TempDir()
	deps, created := newWorkerDeps(t, root)
	tl := &createWorkerTool{deps: deps}

	res := tl.Execute(context.Background(), map[string]any{"name": "x"})
	if res.Success {
		t.Error("缺 duties 应被拒")
	}
	if len(*created) != 0 {
		t.Error("被拒时不该落 Bot")
	}
}

// TestCreateWorkerReusesExisting 传已有 bot_id 时复用，不新建、不重复落库。
func TestCreateWorkerReusesExisting(t *testing.T) {
	root := t.TempDir()
	deps, created := newWorkerDeps(t, root)
	tl := &createWorkerTool{deps: deps}

	res := tl.Execute(context.Background(), map[string]any{
		"bot_id": "bot_backend", "needs_workdir": true, "project_slug": "api",
	})
	if !res.Success {
		t.Fatalf("复用已有 Bot 应成功: %s", res.Error)
	}
	if len(*created) != 0 {
		t.Errorf("复用路径不该新建 Bot，got %d", len(*created))
	}
	if !strings.Contains(res.Output, `"reused":true`) {
		t.Errorf("输出应标明 reused: %s", res.Output)
	}
}

// TestCreateWorkerUnknownBotID 传了不存在的 bot_id 应拒（不静默新建一个人）。
func TestCreateWorkerUnknownBotID(t *testing.T) {
	root := t.TempDir()
	deps, created := newWorkerDeps(t, root)
	tl := &createWorkerTool{deps: deps}

	res := tl.Execute(context.Background(), map[string]any{"bot_id": "bot_nope", "name": "x", "duties": "y"})
	if res.Success {
		t.Error("未知 bot_id 应被拒")
	}
	if len(*created) != 0 {
		t.Error("不该悄悄新建")
	}
}

// TestCreateWorkerNeedsRootRoot 未配置 workers_root 时 needs_workdir=true 必须明确报错，
// 不能回落 cwd 建目录。
func TestCreateWorkerNeedsRootRoot(t *testing.T) {
	deps := &WorkerToolDeps{Owner: "u1"} // WorkersRoot 空
	tl := &createWorkerTool{deps: deps}

	res := tl.Execute(context.Background(), map[string]any{
		"name": "x", "duties": "y", "tools": []any{"ReadFile"},
		"needs_workdir": true, "project_slug": "p",
	})
	if res.Success {
		t.Error("workers_root 未配置时应报错")
	}
	if !strings.Contains(res.Error, "workers_root") {
		t.Errorf("错误应指出 workers_root 缺失，got %q", res.Error)
	}
}

// TestSanitizePathSegment bot_id 里的冒号/斜杠不能逃出专用区。
func TestSanitizePathSegment(t *testing.T) {
	cases := map[string]string{
		"bot_backend": "bot_backend",
		"bot:x":       "bot_x",
		"../evil":     "___evil", // 点与斜杠都换成下划线（不裁首尾，避免结果依赖输入位置）
		"":            "worker",
		"...":         "worker",
		"a b":         "a_b",
		"C:/Windows":  "C__Windows",
	}
	for in, want := range cases {
		got := sanitizePathSegment(in)
		if got != want {
			t.Errorf("sanitizePathSegment(%q) = %q, want %q", in, got, want)
		}
		if strings.ContainsAny(got, `/\:`) {
			t.Errorf("清洗结果 %q 仍含路径分隔符", got)
		}
	}
}

// TestWorkerToolsRegistered 工具集与 RouterTools 对拍（两个方向）。
func TestWorkerToolsRegistered(t *testing.T) {
	tools := WorkerTools(&WorkerToolDeps{})
	if len(tools) != 1 || tools[0].Name() != "create_worker" {
		t.Fatalf("WorkerTools 应只含 create_worker，got %v", tools)
	}
	if !IsRouterTool("create_worker") {
		t.Error("create_worker 必须在 RouterTools 白名单里（否则工具存在却不可达）")
	}
	if d, ok := tools[0].(interface{ Description() string }); !ok || strings.TrimSpace(d.Description()) == "" {
		t.Error("Description 为空（LLM 无法判断何时调用）")
	}
}

// TestCreateWorkerReusesSameName 同名视为同一个 Worker，不重复建。
//
// 2026-12-07 事故：create_worker 建的 Bot 派工必失败（unknown role），模型的
// 反应是"没建成再来一次"，最后花名册里躺了 4 个同名「AI事件调研助手」。
// 根因已修，但重试本身是合理行为（网络抖动、建到一半失败），所以还得防重复
// 落库：同一 owner 下同名直接复用并把 bot_id 告诉模型。
func TestCreateWorkerReusesSameName(t *testing.T) {
	root := t.TempDir()
	deps, created := newWorkerDeps(t, root)
	deps.BotFindByName = func(_ context.Context, name string) (store.BotRow, bool, error) {
		if name == "调研员" {
			return store.BotRow{ID: "bot_existing", Name: "调研员"}, true, nil
		}
		return store.BotRow{}, false, nil
	}
	tl := &createWorkerTool{deps: deps}

	res := tl.Execute(context.Background(), map[string]any{
		"name":   "调研员",
		"duties": "调研",
		"tools":  []any{"ReadFile"},
	})
	if !res.Success {
		t.Fatalf("同名时应复用而不是报错: %s", res.Error)
	}
	if len(*created) != 0 {
		t.Fatalf("同名时不该新建 Bot，实际建了 %d 个", len(*created))
	}
	if !strings.Contains(string(res.Output), "bot_existing") {
		t.Errorf("应把已存在的 bot_id 返回给模型，实际: %s", string(res.Output))
	}
	if !strings.Contains(string(res.Output), "已经存在") {
		t.Errorf("应说明复用原因，实际: %s", string(res.Output))
	}
}

// 显式给了 bot_id 时不走同名检查——调用方明确要哪个就用哪个。
func TestCreateWorkerSameNameSkippedWhenBotIDGiven(t *testing.T) {
	root := t.TempDir()
	deps, _ := newWorkerDeps(t, root)
	called := false
	deps.BotFindByName = func(context.Context, string) (store.BotRow, bool, error) {
		called = true
		return store.BotRow{ID: "bot_other", Name: "同名的别人"}, true, nil
	}
	tl := &createWorkerTool{deps: deps}

	res := tl.Execute(context.Background(), map[string]any{
		"bot_id": "bot_backend",
		"name":   "随便起的名",
	})
	if !res.Success {
		t.Fatalf("复用已有 bot_id 应成功: %s", res.Error)
	}
	if called {
		t.Error("显式给了 bot_id 时不该再按名字查（会抢走调用方指定的 Bot）")
	}
}

// TestCreateWorkerAlwaysGrantsSendMessage 新建 Worker 的工具面必须自动带 send_message。
//
// 2026-12-07 事故：路由派 bot_scout 去做「调研最近 AI 大事」，它只有
// ReadFile/ListDir/SearchInFiles，没有联网工具。它能察觉「我没这个能力」，
// 但**没有通道告诉路由** —— 只能在终答写一句「我做不了」就收摊。
// 路由看到的是「已完成」的工单，用户看到一份「查不到」的报告，
// 没人知道真正原因是「派错了人」。
//
// 所以 send_message 是平台硬需求，不能靠模型填 tools 时自觉想起。
func TestCreateWorkerAlwaysGrantsSendMessage(t *testing.T) {
	root := t.TempDir()
	deps, created := newWorkerDeps(t, root)
	tl := &createWorkerTool{deps: deps}

	// 模型只写了干活要用的工具，完全没提 send_message。
	res := tl.Execute(context.Background(), map[string]any{
		"name": "只读侦察", "duties": "查资料",
		"tools": []any{"ReadFile", "ListDir"},
	})
	if !res.Success {
		t.Fatalf("create_worker 应成功: %s", res.Error)
	}
	if len(*created) != 1 {
		t.Fatalf("应新建 1 个 Bot，got %d", len(*created))
	}
	has := false
	for _, tool := range (*created)[0].Tools {
		if tool == "send_message" {
			has = true
		}
	}
	if !has {
		t.Errorf("Worker 工具面必须自动带 send_message（上报能力缺口的唯一通道），实际: %v",
			(*created)[0].Tools)
	}
}

// TestCreateWorkerDoesNotDuplicateSendMessage 已经写了 send_message 时不重复追加。
func TestCreateWorkerDoesNotDuplicateSendMessage(t *testing.T) {
	root := t.TempDir()
	deps, created := newWorkerDeps(t, root)
	tl := &createWorkerTool{deps: deps}

	res := tl.Execute(context.Background(), map[string]any{
		"name": "带上报的", "duties": "查资料并上报",
		"tools": []any{"ReadFile", "send_message"},
	})
	if !res.Success {
		t.Fatalf("create_worker 应成功: %s", res.Error)
	}
	n := 0
	for _, tool := range (*created)[0].Tools {
		if tool == "send_message" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("send_message 应恰好出现 1 次，实际 %d 次: %v", n, (*created)[0].Tools)
	}
}
