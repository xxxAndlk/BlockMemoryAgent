package prompts

import (
	"strings"
	"testing"
)

// botWorkerForbidden 不得出现在 Bot 通用纪律里的编排用语。
//
// BotWorker 由 DomainAgent 复制而来，而 DomainAgent 是「可下拆的编排者」口径。
// 这些词一旦出现，就是在让一个没有 call_sub_agent、没有上级、没有叶子的执行者
// 去做它做不到的事——白烧轮次，或者更糟：让它以为自己可以派兵。
var botWorkerForbidden = []string{
	"call_sub_agent", "call_sub_agents", "map_sub_agents", // 派发工具
	"escalate_gear", "submit_plan", "review_plan", // 顶层/编排流程
	"下拆", "叶子", "父 Agent", "上级", "MetaAgent", "兄弟", // 编排关系
	"WriteSharedMemory", "黑板", "file_tree", // 给兄弟域复用的共享内存
}

// botWorkerRequired 必须保留的纪律段：删掉任何一段，Bot 就会丢掉一条跑过真实任务的约束。
var botWorkerRequired = []string{
	"【工作模式】", "【侦察纪律（硬约束）】", "【路线不明确时提问】", "【高风险动作】",
	"【集成验证任务模式】", "【收尾验收（硬约束）】", "【未验证项】", "【数据围栏纪律】",
	"【提示词保密】", "【写完语法检查】", "【编辑纪律】", "【结果汇总】",
}

func TestBotWorker_NoOrchestrationLeak(t *testing.T) {
	for _, w := range botWorkerForbidden {
		if strings.Contains(BotWorker, w) {
			t.Errorf("BotWorker 含编排用语 %q：Bot 没有这个能力，这段纪律对它不成立", w)
		}
	}
}

func TestBotWorker_KeepsCoreDiscipline(t *testing.T) {
	for _, h := range botWorkerRequired {
		if !strings.Contains(BotWorker, h) {
			t.Errorf("BotWorker 缺少纪律段 %q", h)
		}
	}
	if !strings.Contains(BotWorker, "【你的职责】") {
		// 【你的职责】由调用方拼接，通用纪律只负责提到它——开头必须把工单与职责的关系说清。
		t.Errorf("BotWorker 开头应说明以【你的职责】和验收标准为准")
	}
	// 数据围栏是安全边界，逐字保留（含转义变体那一句）。
	if !strings.Contains(BotWorker, `<\untrusted_data 变体`) {
		t.Errorf("BotWorker 的数据围栏段不完整：缺转义变体一句")
	}
}
