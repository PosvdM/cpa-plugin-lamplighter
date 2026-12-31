package engine

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/notify"
)

// ErrResetSource means a page asked for a site other than those of Engine.resetPages.
var ErrResetSource = errors.New("未知的重置来源")

// 各站点按出口 IP 限制为每小时 60 次。页面合用 36 次，给后台转发和其他客户端留出余量。
const resetPageBudget = 36

type resetPages struct {
	source   notify.ResetSource
	gate     chan struct{}
	pages    map[int]cachedResetPage
	attempts []time.Time
	retryAt  time.Time
}

type cachedResetPage struct {
	page    notify.ResetPage
	expires time.Time
}

func newResetPages(source notify.ResetSource) *resetPages {
	return &resetPages{source: source, gate: make(chan struct{}, 1), pages: make(map[int]cachedResetPage)}
}

// ResetPage 在请求中读取，不占用点火和通知的后台循环。来自不同设备的请求
// 按站点串行，再查缓存，避免重复请求；另一个站点可以同时读。与新版本检查一样，
// 插件在 CPA 配置中停用时不读，正在停止时中止读取。
func (e *Engine) ResetPage(ctx context.Context, source string, page int) (notify.ResetPage, error) {
	site := e.resetPages[source]
	if site == nil {
		return notify.ResetPage{}, ErrResetSource
	}
	e.mu.Lock()
	enabled := e.enabled
	e.mu.Unlock()
	if !enabled {
		return notify.ResetPage{}, ErrNotRunning
	}
	select {
	case site.gate <- struct{}{}:
		defer func() { <-site.gate }()
	case <-ctx.Done():
		return notify.ResetPage{}, ctx.Err()
	case <-e.stopCh:
		return notify.ResetPage{}, ErrNotRunning
	}
	select {
	case <-ctx.Done():
		return notify.ResetPage{}, ctx.Err()
	case <-e.stopCh:
		return notify.ResetPage{}, ErrNotRunning
	default:
	}
	now := e.now()
	if hit, ok := site.pages[page]; ok && now.Before(hit.expires) {
		hit.page.FreshFor = max(1, int(hit.expires.Sub(now)/time.Second))
		return hit.page, nil
	}
	for len(site.attempts) > 0 && !now.Before(site.attempts[0].Add(time.Hour)) {
		site.attempts = site.attempts[1:]
	}
	if now.Before(site.retryAt) || len(site.attempts) >= resetPageBudget {
		return notify.ResetPage{}, errors.New("重置记录查询受限")
	}
	ctx, cancel := context.WithTimeout(ctx, e.config().RequestTimeout())
	defer cancel()
	go func() {
		select {
		case <-e.stopCh:
			cancel()
		case <-ctx.Done():
		}
	}()
	site.attempts = append(site.attempts, now)
	data, wait, err := notify.FetchResetPage(ctx, site.source, page, http.DefaultClient, "cpa-plugin-lamplighter/"+e.version)
	if err != nil {
		// 插件停止会取消请求，这不是站点的错误，也不计退避。
		if e.stopping() {
			return notify.ResetPage{}, ErrNotRunning
		}
		if !errors.Is(err, context.Canceled) {
			site.retryAt = e.now().Add(max(wait, 30*time.Second))
		}
		return notify.ResetPage{}, err
	}
	// 上游按页码分页。首屏变化时，后面的记录可能已经移动到另一页。
	if page == 1 && !reflect.DeepEqual(site.pages[1].page, data) {
		clear(site.pages)
	}
	for n, hit := range site.pages {
		if n != 1 && !now.Before(hit.expires) {
			delete(site.pages, n)
		}
	}
	const lifetime = 5 * time.Minute
	site.pages[page] = cachedResetPage{page: data, expires: e.now().Add(lifetime)}
	data.FreshFor = int(lifetime / time.Second)
	return data, nil
}
