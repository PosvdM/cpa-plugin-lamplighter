package engine

import (
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// absentRetention 是账号从 CPA 凭证列表消失后，仍保留其通知基线、点火状态、
// 套餐、凭证问题和冷却通知记录的时间。只用成功读到的原始列表判断，停用账号或取消监控不算消失。
const absentRetention = 40 * 24 * time.Hour

// groupAuthIndex 从组键 provider:auth_index:group 取出 auth_index，
// 无法判断归属的键返回空，不参与清理。
func groupAuthIndex(key string) string {
	if parts := strings.SplitN(key, ":", 3); len(parts) == 3 {
		return parts[1]
	}
	return ""
}

// retireAbsent 由主循环在替换账号列表时调用，调用方持有 mu。
func (e *Engine) retireAbsent(entries []pluginapi.HostAuthFileEntry) {
	st := e.state
	if st == nil {
		return
	}
	present := make(map[string]bool, len(entries))
	for _, entry := range entries {
		present[entry.AuthIndex] = true
	}
	now := e.now()
	expired := map[string]bool{}
	for authIndex, since := range st.AbsentSince {
		switch {
		case present[authIndex] || since > now.Unix():
			delete(st.AbsentSince, authIndex)
			e.dirty = true
		case now.Sub(time.Unix(since, 0)) >= absentRetention:
			expired[authIndex] = true
		}
	}
	mark := func(authIndex string) {
		if authIndex == "" || present[authIndex] {
			return
		}
		if _, ok := st.AbsentSince[authIndex]; ok {
			return
		}
		if st.AbsentSince == nil {
			st.AbsentSince = map[string]int64{}
		}
		st.AbsentSince[authIndex] = now.Unix()
		e.dirty = true
	}
	for authIndex := range st.Plans {
		mark(authIndex)
	}
	for authIndex := range st.Credentials {
		mark(authIndex)
	}
	for authIndex := range st.CooldownNotices {
		mark(authIndex)
	}
	for key := range st.Groups {
		authIndex := groupAuthIndex(key)
		mark(authIndex)
		if expired[authIndex] {
			delete(st.Groups, key)
			delete(e.hiddenRead, key)
		}
	}
	for key := range st.Scheduler {
		authIndex := groupAuthIndex(key)
		mark(authIndex)
		if expired[authIndex] {
			delete(st.Scheduler, key)
		}
	}
	for authIndex := range expired {
		delete(st.AbsentSince, authIndex)
		delete(st.Plans, authIndex)
		delete(st.Credentials, authIndex)
		delete(st.CooldownNotices, authIndex)
		delete(e.credProblems, authIndex)
		delete(e.plans, authIndex)
		delete(e.credNoticeTried, authIndex)
		delete(e.passiveAt, authIndex)
		delete(e.activeAt, authIndex)
		delete(e.probed, authIndex)
		delete(e.fableSeen, authIndex)
		e.dirty = true
	}
}
