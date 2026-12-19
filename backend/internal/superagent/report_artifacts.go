package superagent

// report_artifacts.go 把 Worker 本次执行登记的可视成果塞进工单回执（2026-12-19）。
//
// 此前 ReportCard 组件已经支持 artifacts，但回执 detail 里从来没有这个字段：
// ShowArtifact 的 Result.Artifacts 只被 tool registry 写进了 session_events，
// 而 Worker 跑在路由会话收口之后，handleToolEvent 会丢弃"非运行会话"的事件，
// 于是报告卡即使接了数据源也大概率查不到。现在改为随执行结果走：
//   agent.ToolResult.Artifacts → ReactResult.Artifacts → dispatcher ticketFinisher
//   → Executor.FinishAttemptByStatus → outbox detail.artifacts。
// 这条链只在内存里传，不增加表/列，也不改变 session_events 的既有留痕。

import (
	"strings"

	"github.com/blockmemory/agent/backend/internal/domain/tool"
)

// reportArtifactsMax 报告卡最多展示的成果数。与前端 ReportCard 的 slice(0,4) 对齐：
// 卡片是摘要，不是产物列表；完整产物仍在 Worker 详情页/会话工作区。
const reportArtifactsMax = 4

// capReportArtifacts 对回执里的成果做展示前收口：
//   - 空路径丢弃（前端无法拼 URL）；
//   - 同路径以后一次为准（ShowArtifact 对同一文件重复登记时，新版在数组后部）；
//   - 去掉 Data（widget 初始 JSON 可能很大，报告卡只渲染链接，不回灌这份数据）；
//   - 最多保留最后 N 个（最新登记的是最终交付，早期中间稿让位）。
//
// 返回 nil 表示没有可展示成果，调用方据此不写 detail.artifacts。
func capReportArtifacts(in []tool.Artifact, max int) []tool.Artifact {
	if max <= 0 {
		max = reportArtifactsMax
	}
	// nil 而不是空切片：调用方按 len==0 判断即可，但测试/序列化里 nil 明确表示
	// “没有可写字段”，避免回执里出现 `"artifacts":[]` 这种空壳字段。
	var out []tool.Artifact
	for _, a := range in {
		path := strings.TrimSpace(a.Path)
		if path == "" {
			continue
		}
		a.Path = path
		a.Data = "" // 见函数注释：报告卡不消费 widget 初始数据
		// 同路径的旧条目先移除，再追加到末尾——**更新也算一次新的登记**。
		// 若只原地替换，后面的截断会按“首次登记顺序”把这条最新修订当成旧稿删掉
		// （2026-12-19 单测实测：a.png 先出现、后更新，截 4 个时被误删）。
		kept := out[:0]
		for _, e := range out {
			if e.Path != path {
				kept = append(kept, e)
			}
		}
		out = append(kept, a)
	}
	if len(out) > max {
		out = out[len(out)-max:]
	}
	return out
}
