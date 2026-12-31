package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/quota"
)

// ResetPage 供管理页面浏览公开记录，不经过通知的时效过滤和已读标记。
type ResetPage struct {
	Items    []ResetItem `json:"items"`
	More     bool        `json:"more"`
	Total    int         `json:"total"`
	FreshFor int         `json:"fresh_for,omitempty"` // 首次读取或命中缓存后，距缓存到期的秒数。
}

// ResetItem 只保留页面需要的字段。页面可随时切换语言和时区。
type ResetItem struct {
	ID         string            `json:"id"`
	Version    int               `json:"version,omitempty"`
	Schedule   string            `json:"schedule,omitempty"`
	State      string            `json:"state"`
	Start      time.Time         `json:"start,omitzero"`
	End        time.Time         `json:"end,omitzero"`
	Deadline   bool              `json:"deadline,omitempty"`
	Banked     bool              `json:"banked,omitempty"`
	Announced  time.Time         `json:"announced,omitzero"`
	Scope      map[string]string `json:"scope"`
	Confidence *float64          `json:"confidence,omitempty"`
	Text       string            `json:"text,omitempty"`
	Post       string            `json:"post,omitempty"`
	Details    map[string]string `json:"details"`
}

// FetchResetPage 只替换固定地址的页码。两个站点的 kind=all 都把未过期的排期放在最前面，
// 已兑现的排期只返回完成记录。限流时返回站点要求的等待时间。
func FetchResetPage(ctx context.Context, src ResetSource, page int, client *http.Client, agent string) (ResetPage, time.Duration, error) {
	u, err := url.Parse(src.RecordsURL)
	if err != nil {
		return ResetPage{}, 0, err
	}
	q := u.Query()
	q.Set("page", strconv.Itoa(page))
	u.RawQuery = q.Encode()
	raw, headers, err := readResetFeed(ctx, src.Name, u.String(), client, agent)
	if err != nil {
		seconds, _ := strconv.ParseUint(headers.Get("Retry-After"), 10, 32)
		return ResetPage{}, time.Duration(seconds) * time.Second, err
	}
	var response struct {
		OK   bool `json:"ok"`
		Data struct {
			Page    int           `json:"page"`
			Items   []ResetRecord `json:"items"`
			HasNext *bool         `json:"hasNext"`
			Total   int           `json:"total"`
		} `json:"data"`
	}
	err = json.Unmarshal(raw, &response)
	data := response.Data
	if err != nil || !response.OK || data.Page != page || data.HasNext == nil || data.Items == nil ||
		len(data.Items) > 10 || (*data.HasNext && len(data.Items) == 0) {
		return ResetPage{}, 0, fmt.Errorf("%s 分页数据异常", src.Name)
	}
	result := ResetPage{Items: []ResetItem{}, More: *data.HasNext, Total: data.Total}
	for _, r := range data.Items {
		if r.str("id") == "" || (!isSchedule(r) && r.str("kind") != "reset_completed") {
			return ResetPage{}, 0, fmt.Errorf("%s 重置记录异常", src.Name)
		}
		result.Items = append(result.Items, resetItem(src, r))
	}
	return result, 0, nil
}

var postID = regexp.MustCompile(`^[0-9]{1,30}$`)

func resetItem(src ResetSource, r ResetRecord) ResetItem {
	item := ResetItem{
		ID: r.str("signalId"), Announced: quota.ParseTime(r["announcedAt"]),
		State: "completed", Banked: r.str("resetType") == "banked",
		Scope: make(map[string]string), Details: make(map[string]string),
	}
	// signalId 在来源帖子被替换后保持不变；旧接口只有帖子 ID。
	if item.ID == "" {
		item.ID = RecordKey(r)
	}
	if version, ok := r["signalVersion"].(float64); ok && version > 0 {
		item.Version = int(version)
	}
	if isSchedule(r) && r.str("scheduleState") != "fulfilled" {
		item.Schedule = eventKey(r)
		item.Start, item.End = scheduleWindow(r)
		item.Deadline = r.str("scheduleConstraint") == "deadline"
		item.State = r.str("scheduleState")
		if item.State != "pending" && item.State != "elapsed" {
			item.State = "unknown"
		}
	} else {
		item.Start = quota.ParseTime(r["completedAt"])
		if item.Start.IsZero() && !isSchedule(r) {
			item.Start = quota.ParseTime(r["effectiveAt"])
		}
	}
	if c, ok := r["confidence"].(float64); ok && c >= 0 && c <= 1 {
		item.Confidence = &c
	}
	item.Text, _ = r["text"].(string)
	// 不把第三方返回的 URL 当作可点击的链接。只按帖子编号和站点的固定路径生成。
	if source, ok := r["source"].(map[string]any); ok && source["origin"] == "x" {
		if id, _ := source["postId"].(string); postID.MatchString(id) {
			item.Post = "https://x.com/i/status/" + id
		}
	}
	for _, lang := range []string{LangZH, LangEN} {
		item.Scope[lang] = resetScope(r, lang)
		if !item.Announced.IsZero() {
			item.Details[lang] = src.historyPage(item.Announced, lang)
		} else if id, manual := strings.CutPrefix(r.str("id"), "manual:"); manual && !item.Start.IsZero() && id != "" {
			item.Details[lang] = src.historyPage(item.Start, lang) + "?event=" + url.QueryEscape(id)
		}
	}
	return item
}

func resetScope(r ResetRecord, lang string) string {
	scope, _ := r["scope"].(map[string]any)
	labels := []string{resetTypeLabel(r.str("resetType"), lang)}
	for _, label := range []string{scopeLabel(scope, lang), modelsLabel(scope, lang)} {
		if label != "" {
			labels = append(labels, label)
		}
	}
	for _, window := range stringList(scope["windows"]) {
		switch window {
		case "five_hour", "weekly":
			labels = append(labels, T(lang, "reset_"+window))
		case "unknown":
		default:
			labels = append(labels, window)
		}
	}
	return strings.Join(labels, " · ")
}
