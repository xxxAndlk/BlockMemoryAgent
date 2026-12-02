package bootstrap

// profile_extractor.go 实现 TODO #28 用户画像的会话完成自动提取 + 2026-09-02 期 1 Merge 整理：
// 提取：轻量模型扫用户消息提取稳定偏好增量（与 llmFactExtractor 同模式：CallLightweightWithRetry + JSON 解析）。
// 合并：轻量模型对目标小节自动行做去重/冲突归档重写，产出 MergePlan（人工行保护在 userprofile/merge.go）。

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/blockmemory/agent/backend/internal/domain/subagent"
	"github.com/blockmemory/agent/backend/internal/model"
	"github.com/blockmemory/agent/backend/internal/userprofile"
)

// extractProfilePreferences 从用户对话文本中提取 1-3 条稳定偏好。
// 提取失败/非 JSON 返回 error，调用方（ReactService.extractProfilePreferences）零副作用跳过。
func extractProfilePreferences(ctx context.Context, factory *model.ModelFactory, text string) ([]string, error) {
	prompt := fmt.Sprintf(`从以下用户消息中提取 1-3 条稳定的用户偏好（沟通风格/技术栈/确认频率/任务拆解粒度等长期偏好）。
只提取明确、可复用的陈述；一次性的具体任务指令不算偏好；不确定就不要提取。

要求:
- 每条简洁完整，不超过 60 字
- 输出 JSON 字符串数组,如 ["沟通风格: 直接给结论不要铺垫", "技术栈偏好: Go 与 VUE"]
- 不要输出任何其他文本、不要 markdown 围栏

用户消息:
%s`, truncateForPrompt(text, 4000))
	resp, err := factory.CallLightweightWithRetry(ctx, prompt)
	if err != nil {
		return nil, fmt.Errorf("call lightweight: %w", err)
	}
	return subagent.ParseFactsJSON(resp)
}

// mergePreferences 把偏好增量合并进现有小节（设计 §4 Merge 流程）：
// 轻量模型读当前自动行视图 + 归档视图（只读）+ 本会话否决清单（作废判据）+ 增量，
// 产出 MergePlan（合并后各行 + 被替换归档行）。解析失败返回 error，调用方降级直写归档小节。
func mergePreferences(ctx context.Context, factory *model.ModelFactory, view userprofile.MergeView, archive, rejected, increments []string) (userprofile.MergePlan, error) {
	var b strings.Builder
	b.WriteString("现有档案各小节的自动行（已带时间戳的机器行；无时间戳的人工行不在其中且永不可改）：\n")
	for _, sec := range sortedViewSections(view) {
		lines := view[sec]
		b.WriteString(sec)
		b.WriteString(": ")
		if len(lines) == 0 {
			b.WriteString("（空）")
		} else {
			b.WriteString(strings.Join(lines, " | "))
		}
		b.WriteString("\n")
	}
	if len(archive) > 0 {
		b.WriteString("\n已归档的历史行（只读判据：与归档行矛盾的新增量直接丢弃；不得把归档行写回现行小节——它们是已被废止的内容）：\n")
		for _, a := range archive {
			b.WriteString("- ")
			b.WriteString(a)
			b.WriteString("\n")
		}
	}
	if len(rejected) > 0 {
		b.WriteString("\n本会话用户否决清单（作废判据：现行行与清单矛盾的移入 archived；增量与清单矛盾的直接丢弃）：\n")
		for _, r := range rejected {
			b.WriteString("- ")
			b.WriteString(r)
			b.WriteString("\n")
		}
	}
	b.WriteString("\n新增增量:\n")
	if len(increments) == 0 {
		b.WriteString("（本轮没有新增偏好；只执行「用户否决清单」的归档：把与被否决方案矛盾的现行行移入 archived，不要新增任何行）\n")
	}
	for i, inc := range increments {
		fmt.Fprintf(&b, "%d. %s\n", i+1, inc)
	}
	prompt := fmt.Sprintf(`你是偏好档案整理器。把新增增量合并进现有档案小节。

规则:
- 去重：与现有行语义重复的增量不再新增
- 近重复整理：现有行之间语义近重复/互为子集的也要合并为一条（保留信息并集、去掉重复表述）——历史冗余借本轮一并清理，不要原样搬运
- 冲突：新增量与现有行矛盾时（如 npm vs pnpm）新表述生效，被替换的现有行放入 archived
- 跨小节一致性自检（重要）：矛盾可能分散在不同小节/不同行——例如「技术栈」写着"使用拼接骨架模拟行走"、「偏好」写着"不做部位拼接"，两者互斥却会同时注入模型。输出前必须通读 merged 的全部小节，把同一决策轴上的互斥表述收敛为一条（保留与新增量/用户否决一致的那条），其余移入 archived；**禁止把两个互斥方案同时留在现行档案里**
- 作废：现行行与"用户否决清单"或"已归档历史行"矛盾时，现行行移入 archived（用户否决优先于历史沉淀）
- 防复活：增量与已归档历史行相同或语义等同的，直接丢弃（历史已废止，不得借增量复活进 merged）
- archived 输出自查：不得包含已归档历史行（避免同文本反复归档）；同文本只输出一次
- 小节规模：每个小节合并后不超过 30 行；超出时把最弱、最项目特定的行并入更强的行或移入 archived（现行小节是注入上下文的"当前生效约定"，不是历史堆积）
- 增量归属哪个小节由你判断（只能是上面列出的现有小节名）；不属于任何小节的丢弃
- 与现有内容无关且无需整理的小节不要输出
- 每行不超过 60 字、不带时间戳、不带序号（合并行以信息完整为先，可适当超长但需精炼）
- 输出 JSON 对象（不要 markdown 围栏）:
  {"merged": {"小节名": ["合并后该小节全部自动行", ...]}, "archived": ["被替换的旧行文本", ...]}
- merged 各小节是**完整替换**后的最终列表（现有行整理合并 + 新增量去重后的结果）；无变化的小节不要输出

%s

现在输出 JSON：`, b.String())
	resp, err := factory.CallLightweightWithRetry(ctx, prompt)
	if err != nil {
		return userprofile.MergePlan{}, fmt.Errorf("call lightweight: %w", err)
	}
	return parseMergePlan(resp)
}

// sortedViewSections 稳定排序视图小节名（prompt 输出确定性）。
func sortedViewSections(view userprofile.MergeView) []string {
	keys := make([]string, 0, len(view))
	for k := range view {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// parseMergePlan 解析合并计划 JSON（剥围栏/截取首尾大括号，容错与 ParseFactsJSON 同风格）。
func parseMergePlan(resp string) (userprofile.MergePlan, error) {
	cleaned := strings.TrimSpace(resp)
	cleaned = strings.TrimPrefix(cleaned, "```json")
	cleaned = strings.TrimPrefix(cleaned, "```")
	cleaned = strings.TrimSuffix(cleaned, "```")
	start := strings.Index(cleaned, "{")
	end := strings.LastIndex(cleaned, "}")
	if start < 0 || end <= start {
		return userprofile.MergePlan{}, fmt.Errorf("no JSON object in response")
	}
	var raw struct {
		Merged   map[string][]string `json:"merged"`
		Archived []string            `json:"archived"`
	}
	if err := json.Unmarshal([]byte(cleaned[start:end+1]), &raw); err != nil {
		return userprofile.MergePlan{}, fmt.Errorf("unmarshal merge plan: %w", err)
	}
	return userprofile.MergePlan{Merged: raw.Merged, Archived: raw.Archived}, nil
}
