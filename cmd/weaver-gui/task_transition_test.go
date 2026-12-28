package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func taskTransitionSetup(states map[string]string) func(*tasksFake) {
	return func(f *tasksFake) {
		f.taskMu.Lock()
		tl := f.timelines[fxMain]
		tl.Mission.ClosedAt = 0
		for i := range tl.Packages {
			if state, ok := states[tl.Packages[i].Key]; ok {
				tl.Packages[i].State = state
			}
		}
		for key, state := range states {
			ref := fxMain + "/" + key
			if p, ok := f.packages[ref]; ok {
				p.State = state
				f.packages[ref] = p
			} else {
				f.packages[ref] = taskPackage{
					ID: ref, Key: key, Title: key, State: state, Attempt: 1,
					Attempts: []*taskAttempt{{N: 1, State: state, Worker: "opencode_deepseek", Result: "结果"}},
				}
			}
		}
		f.syncMissionLocked(tl)
		f.taskMu.Unlock()
	}
}

func TestTaskManualClose(t *testing.T) {
	f, a, tt := tasksTesterWith(t, 1180, 4200, taskTransitionSetup(nil))
	openTask(t, tt, fxTitle, "创建主任务")
	tasksContains(t, tt, "待收尾", "结束任务")
	click(t, tt, "结束任务")
	tasksContains(t, tt, "确认结束", "结束后任务会标记为已完成")
	click(t, tt, "确认结束")
	tasksWait(t, tt, "已完成", 3*time.Second)
	tasksAbsent(t, tt, "结束任务")
	calls := f.callsOf("mission.close")
	if len(calls) != 1 || calls[0].Params["id"] != fxMain {
		t.Fatalf("mission.close：%+v", calls)
	}
	waitFor(t, tt, a, func() bool { return !a.busy["tasks:close:"+fxMain] })
	if m, _ := f.mission(fxMain); m.ClosedAt == 0 || m.State != "done" {
		t.Fatalf("任务没有关闭：%+v", m)
	}
}

func TestTaskManualVerdictAcceptAndReturn(t *testing.T) {
	f, a, tt := tasksTesterWith(t, 1180, 4200, taskTransitionSetup(map[string]string{
		"server": "awaiting_verdict", "workers": "awaiting_verdict",
	}))
	openTask(t, tt, fxTitle, "创建主任务")
	tasksContains(t, tt, "待结论", "结束任务")

	click(t, tt, "server")
	tasksWait(t, tt, "手动流转", 3*time.Second)
	tasksContains(t, tt, "确认采纳", "退回修改")
	click(t, tt, "确认采纳")
	tasksWait(t, tt, "server · 已采纳", 3*time.Second)
	waitFor(t, tt, a, func() bool { return !a.busy["tasks:transition:"+fxMain+":server:accept"] })
	calls := f.callsOf("verdict")
	if len(calls) != 1 || calls[0].Params["package"] != fxMain+"/server" || calls[0].Params["verdict"] != "accept" || calls[0].Params["note"] != "" {
		t.Fatalf("verdict accept：%+v", calls)
	}

	tt.Key(0, ui.KeyEscape)
	tt.Advance(time.Second)
	tasksAbsent(t, tt, "手动流转")
	click(t, tt, "workers")
	tasksWait(t, tt, "退回修改", 3*time.Second)
	click(t, tt, "退回修改")
	tasksContains(t, tt, "确认退回", "退回后工作包会重新排队")
	click(t, tt, "确认退回")
	tasksContains(t, tt, "请填写退回原因")
	if n := len(f.callsOf("verdict")); n != 1 {
		t.Fatalf("空原因也发起了退回：%+v", f.callsOf("verdict"))
	}
	edit(t, tt, "退回原因", "补上边界测试", false)
	click(t, tt, "确认退回")
	tasksWait(t, tt, "workers · 待定", 3*time.Second)
	waitFor(t, tt, a, func() bool { return !a.busy["tasks:transition:"+fxMain+":workers:return"] })
	calls = f.callsOf("verdict")
	if len(calls) != 2 || calls[1].Params["package"] != fxMain+"/workers" || calls[1].Params["verdict"] != "return" || calls[1].Params["note"] != "补上边界测试" {
		t.Fatalf("verdict return：%+v", calls)
	}
}

func TestTaskManualRetryAndCancel(t *testing.T) {
	f, a, tt := tasksTesterWith(t, 1180, 4200, taskTransitionSetup(map[string]string{
		"shell": "failed", "accounts": "running",
	}))
	openTask(t, tt, fxTitle, "创建主任务")
	tasksContains(t, tt, "进行中")
	tasksAbsent(t, tt, "结束任务")

	click(t, tt, "shell")
	tasksWait(t, tt, "重新尝试", 3*time.Second)
	tasksContains(t, tt, "手动流转", "取消此包")
	click(t, tt, "重新尝试")
	tasksWait(t, tt, "shell · 待定", 3*time.Second)
	waitFor(t, tt, a, func() bool { return !a.busy["tasks:transition:"+fxMain+":shell:retry"] })
	if calls := f.callsOf("retry"); len(calls) != 1 || calls[0].Params["package"] != fxMain+"/shell" {
		t.Fatalf("retry：%+v", calls)
	}

	tt.Key(0, ui.KeyEscape)
	tt.Advance(time.Second)
	click(t, tt, "accounts")
	tasksWait(t, tt, "取消此包", 3*time.Second)
	click(t, tt, "取消此包")
	tasksContains(t, tt, "确认取消", "取消后该工作包标记为已取消")
	click(t, tt, "确认取消")
	tasksWait(t, tt, "accounts · 已取消", 3*time.Second)
	waitFor(t, tt, a, func() bool { return !a.busy["tasks:transition:"+fxMain+":accounts:cancel"] })
	if calls := f.callsOf("cancel"); len(calls) != 1 || calls[0].Params["package"] != fxMain+"/accounts" {
		t.Fatalf("cancel：%+v", calls)
	}
}
