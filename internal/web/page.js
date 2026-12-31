(function () {
  "use strict";

  var API = "/v0/management/lamplighter";
  var CONFIG_API = "/v0/management/plugins/lamplighter/config";
  var KEY_STORE = "lamplighter-management-key";

  var key = "";
  var status = null;
  var settingsFilled = false;
  var rawConfig = {};
  var chartWindow = "5h";
  var range = "6h";
  var chartSort = "default";
  var chartExpanded = {};
  var chartSelected = null;
  var history = null;
  // The window kind of the series in history. The chart keeps drawing it
  // until the history of a newly chosen window arrives.
  var historyWindow = "";
  var refreshTimer = null;

  function $(id) { return document.getElementById(id); }

  function el(tag, attrs, children) {
    var node = document.createElement(tag);
    if (attrs) {
      Object.keys(attrs).forEach(function (name) {
        var value = attrs[name];
        if (value === undefined || value === null || value === false) return;
        if (name === "text") node.textContent = value;
        else if (name === "class") node.className = value;
        else if (name === "style") node.setAttribute("style", value);
        else if (name.indexOf("on") === 0) node.addEventListener(name.slice(2), value);
        else node.setAttribute(name, value === true ? "" : value);
      });
    }
    (children || []).forEach(function (child) {
      if (child === null || child === undefined) return;
      node.appendChild(typeof child === "string" ? document.createTextNode(child) : child);
    });
    return node;
  }

  function clear(node) { while (node.firstChild) node.removeChild(node.firstChild); }

  // The page runs in a same-origin iframe of the Management Center, so it
  // reads the theme from the parent document: data-theme is "dark", "white"
  // or absent for the default light theme. Opened on its own, it falls back
  // to the theme the Management Center stored in localStorage.
  function parentRoot() {
    try {
      if (window.parent !== window) return window.parent.document.documentElement;
    } catch (e) { /* cross-origin */ }
    return null;
  }

  function applyTheme() {
    var theme = "light";
    var root = parentRoot();
    if (root) {
      var value = root.getAttribute("data-theme");
      if (value === "dark" || value === "white") theme = value;
    } else {
      var stored = "auto";
      try {
        var parsed = JSON.parse(localStorage.getItem("cli-proxy-theme") || "null");
        stored = (parsed && parsed.state && parsed.state.theme) || (parsed && parsed.theme) || stored;
      } catch (e) { /* use auto */ }
      if (stored === "dark" || stored === "white") theme = stored;
      if (stored === "auto" && window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches) theme = "dark";
    }
    if (theme === "light") document.documentElement.removeAttribute("data-theme");
    else document.documentElement.setAttribute("data-theme", theme);
  }

  function watchParent() {
    var root = parentRoot();
    if (!root || !window.MutationObserver) return;
    new MutationObserver(function () { applyTheme(); applyLanguage(); renderChart(); })
      .observe(root, { attributes: true, attributeFilter: ["data-theme", "lang"] });
  }

  // ---- Language ----

  // Every visible text, per language. Keys are used by data-i18n attributes
  // in page.html and by translate() below; {0}, {1} are arguments. A new language
  // adds a dictionary here and a column in internal/notify/text.go.
  var I18N = {
    zh: {
      app_sub: "点灯人", repo_hint: "在 GitHub 上查看",
      update_hint: "有新版本 v{0}，可在 CPA 插件商店更新",
      key_title: "需要管理密钥",
      key_hint: "在管理中心登录时勾选“记住密码”，此页面会直接使用该密钥；否则请在这里输入，密钥只保存在当前标签页。",
      key_placeholder: "CPA 管理密钥",
      key_submit: "确定",
      key_invalid: "管理密钥无效，请重新输入。",
      key_format: "管理密钥只能包含英文字母、数字和符号。",
      refresh_all: "立即刷新全部",
      quota: "额度",
      ignition: "自动点火", ignition_rules: "点火规则", chart_guide: "图表说明",
      today: "今天", tomorrow: "明天",
      col_group: "额度组", col_next: "下次点火", col_reset: "当前重置", col_last: "最近成功", col_model: "模型", col_status: "状态",
      chart_title: "额度变化", chart_window: "额度窗口", chart_range: "时间范围", chart_sort: "排序",
      quota_5h: "5 小时额度", quota_7d: "7 天额度",
      sort_default: "默认排序", sort_low: "最低优先",
      no_data: "无数据",
      legend_ignited: "● 点火成功，×n 为同一时刻的多个目标",
      legend_failed: "✕ 含点火失败",
      legend_reset: "↻ 重置",
      pace_reference: "匀速参考",
      pace_extended: "匀速参考（往回延长）",
      legend_pace_extended: "匀速参考往回延长到周期起点，起点未知时按重置时间倒推",
      legend_pooled: "多账号的服务显示合计额度，点击行查看详情，点击 ▸ 或再点一次展开各账号",
      legend_band: "阴影：账号间的最低到最高",
      legend_estimated: "缺数据的时段按已有的读数和重置时间估算",
      data_table: "数据表",
      col_quota: "额度", col_account: "账号", col_latest: "最新", col_min: "最低", col_max: "最高", col_samples: "样本", col_to_reset: "距重置",
      events: "事件",
      settings: "设置",
      bark_url: "Bark 推送地址", bark_group: "Bark 分组",
      webhook_url: "Webhook 地址", webhook_method: "请求方法", webhook_headers: "请求头（每行一个）", webhook_body: "请求体",
      webhook_body_placeholder: "留空时发送内置的 JSON 消息",
      webhook_success: "成功条件（可选）", webhook_success_hint: "JSON 响应必须包含这些字段和值才算发送成功；留空时只检查 HTTP 状态码",
      webhook_hint: "地址、请求头和请求体中可以使用占位符：{{title}} {{body}} {{text}} {{url}} {{priority}} {{kind}} {{label}} {{time}}。各服务的写法见 README。",
      headers_invalid: "每行写一个请求头，格式为 名称: 值", json_invalid: "请填写 JSON 对象，例如 {\"code\":0}",
      test_notify: "测试推送", test_notify_hint: "发送到所有已配置的渠道；刚修改的设置生效后才发送",
      test_waiting: "等待插件应用新设置…", test_not_applied: "配置尚未生效，未发送测试",
      test_ok: "{0}：已发送", test_failed: "{0}：失败，{1}", test_response: "响应：{0}",
      test_unchecked: "只检查了 HTTP 状态码。飞书、钉钉、企业微信等服务失败时也返回 200，请到客户端确认是否收到，或设置成功条件。",
      test_some_failed: "部分渠道测试失败", test_all_failed: "测试推送失败",
      thresholds: "提醒阈值", remaining_le: "剩余 ≤",
      threshold_notice: "提醒", threshold_low: "偏低", threshold_critical: "告急",
      thresholds_hint: "额度降到每一档时推送一次，耗尽时再推送一次。三档须从高到低，可以相等；前两档也决定额度条和图表的颜色。",
      thresholds_order: "阈值须满足：提醒 ≥ 偏低 ≥ 告急，未保存",
      window_5h: "5 小时窗口", window_7d: "7 天窗口",
      recovery_notify: "额度恢复时通知", reset_reminder: "重置前提醒",
      recovery_notify_5h: "额度恢复时通知 · 5 小时窗口", recovery_notify_7d: "额度恢复时通知 · 7 天窗口",
      reset_reminder_5h: "重置前提醒 · 5 小时窗口", reset_reminder_7d: "重置前提醒 · 7 天窗口",
      reminder_hours: "提前（小时）",
      reminder_hours_5h: "重置前提醒 · 提前（小时） · 5 小时窗口", reminder_hours_7d: "重置前提醒 · 提前（小时） · 7 天窗口",
      hours_empty: "至少填一个小时数；不想提醒请选“关闭”", hours_too_many: "最多填 3 个小时数",
      hours_invalid_5h: "填 0.5～4.5 之间的小时数，用逗号分隔", hours_invalid_7d: "填 1～167 之间的小时数，用逗号分隔",
      mode_off: "关闭", recovery_all: "每次", recovery_after_critical: "告急后",
      reminder_all: "每次", reminder_has_remaining: "有余量",
      mode_off_title: "关闭", recovery_all_title: "每次重置都通知", recovery_after_critical_title: "剩余降到告急阈值及以下后，在下一次重置时通知一次",
      reminder_all_title: "每次重置前都提醒", reminder_has_remaining_title: "剩余高于告急阈值时才提醒",
      notify_modes_hint: "“告急后”：剩余降到告急阈值及以下后，在下一次重置时通知一次。“有余量”：剩余高于告急阈值时才提醒。重置前提醒按“提前（小时）”中填的时间发送，可填 1～3 个，用逗号分隔；每个时间每个周期提醒一次。恢复通知附带上一周期的剩余额度，取自每次重置前 30 秒的查询。",
      quota_queries: "额度查询",
      models_api_key: "模型列表 API key",
      models_api_key_hint: "插件用这个 key 从 CPA 读取模型列表，为自动点火选择模型；不使用自动点火时可以留空。请在 CPA 的 access.api-keys 中新建一个专用 key，不要填管理密钥。",
      poll_interval: "查询间隔（秒）", request_timeout: "请求超时（秒）", history_retention: "历史保留（天）",
      passive_skip: "被动数据跳过窗口（秒）", passive_skip_max: "最多连续跳过（分钟）",
      passive_skip_hint: "整点前这段时间内已有被动数据的账号跳过本轮主动查询；设为 0 则每轮都主动查询。",
      ignition_enabled: "启用自动点火",
      ignition_enable_hint: "从第一次点火起每 5 小时点火一次。错过的点火时刻不补点，等下一个时刻。",
      start_hour: "第一次点火（时）", end_hour: "最后一次点火不晚于（时）",
      ignition_slots: "点火时刻：{0}（{1}）",
      ignition_advanced: "高级：重置后延迟、失败重试间隔和临时错误上限",
      grace: "重置后延迟（秒）", failure_retry: "失败重试间隔（秒）", max_transient: "临时错误上限（次）",
      services: "服务", col_service: "服务", col_ignition_model: "点火模型",
      monitor_service: "监控 {0}", ignite_service: "点火 {0}", model_auto: "自动：{0}",
      ignite_groups: "{0} 点火额度组", no_ignition: "不支持点火", list_or: " 或 ",
      shown_groups: "显示的额度组",
      codex_reset_enabled: "转发 Did Codex Reset 发布的 Codex 重置信号",
      agy_reset_enabled: "转发 Agy Reset 发布的 Antigravity 重置信号",
      reset_pending: "首次开启时推送当前待生效的排期",
      chart_prefs: "额度图表", remember_chart_filters: "记住额度窗口、时间范围和排序",
      remember_chart_filters_hint: "在当前浏览器中记住“额度变化”上次选择的额度窗口、时间范围和排序；关闭后每次打开页面都使用默认选择。",
      remember_chart_expanded: "记住展开的分组",
      remember_chart_expanded_hint: "在当前浏览器中记住“额度变化”中展开的多账号分组，5 小时和 7 天额度共用一套；关闭后每次打开页面分组都是收起的。",
      save_hint: "修改后自动保存到 CPA 的 config.yaml，插件几秒内应用。文本和数字在离开输入框或按回车时保存，保存结果显示在区块标题旁，高级设置按分组显示。",
      language_note: "通知语言跟随最近打开此页面时管理中心的语言，当前为{0}。",
      lang_zh: "中文", lang_en: "English",
      due: "已到", minutes: "{0} 分钟", hours_minutes: "{0} 小时 {1} 分", days: "{0} 天",
      soon: "即将", in_time: "{0}后", just_now: "刚刚", ago: "{0}前",
      reset_now: "已重置",
      state_disabled: "已停用", state_starting: "启动中", state_running: "运行中",
      last_poll: "上次查询 {0}（{1}）", next_poll: "下次 {0}（{1}）",
      config_error: "配置无法解析，仍在使用上一份配置：{0}",
      models_error: "模型列表不可用：{0}",
      notify_off: "未设置 Bark 推送地址或 Webhook 地址，通知已关闭。",
      notify_error: "Webhook 设置无效，未启用：{0}",
      no_models_key: "未设置模型列表 API key，自动点火无法选择模型。",
      remaining_aria: "{0} {1} 剩余",
      source_passive: "被动", source_active: "主动", updated: "更新于 {0}",
      no_accounts: "没有可监控的 {0} 凭证。",
      first_query: "CPA 启动约 20 秒后开始第一次查询。",
      refresh: "刷新", refreshed: "已刷新 {0}",
      account_settings: "账号", rename: "名称",
      rename_hint: "名称写入 CPA 凭证备注的第一行，保留其余各行。留空则按邮箱区分账号；备注有多行时，清空名称须确认删除整条备注。",
      account_order_hint: "拖动手柄调整额度卡片和图表的默认顺序，拖动时按 Esc 可取消。",
      account_name_aria: "{0} 的名称", account_weight_aria: "{0} 的权重", weight_default: "套餐默认值 {0}",
      rename_clear_note: "这个账号的备注还有其他内容。清空名称会删除整条备注，继续吗？",
      weight: "权重", weight_hint: "同一服务有多个账号时，合计按权重平均剩余额度。权重须大于 0，可带小数；留空使用输入框中提示的套餐默认值。",
      weight_invalid: "权重必须是大于 0 的数字",
      cooldown_stale: "额度已恢复，但 CPA 仍冷却到 {0}，期间的请求和点火都会被拒绝；在 CPA 管理中心清除这个账号的冷却。",
      cooldown: "CPA 冷却到 {0}（{1}）",
      blocked_5h: "5 小时额度已用完", blocked_7d: "7 天额度已用完", blocked_other: "{0}额度已用完",
      blocked_until: "{0} 重置后恢复点火", blocked_wait: "额度恢复后恢复点火",
      paused_until: "暂停至 {0}", failures: "失败 {0} 次", rolling: "窗口未开始", normal: "正常",
      suspended: "账号停用", suspended_note: "解封后点“立即点火”，成功后清除停用标记。仅刷新额度不会清除。",
      suspended_note_query: "解封后，额度查询成功即清除停用标记。可点“刷新”立即查询。",
      suspended_note_setup: "解封后需点火成功才能清除停用标记，仅刷新额度不会清除。启用自动点火并选中有 5 小时窗口的额度组后，可点“立即点火”。",
      ignition_note: "每个时刻向每个目标发一次请求。5 小时窗口正在计时时，请求不改变重置时间。窗口重置后 {0} 秒仍在时刻后 9 分钟内时，等到那时再发。5 小时额度已用完时，跳过重置之前的时刻。时刻后 10 分钟内未成功就等下一个时刻，不补点。",
      no_targets: "没有启用点火的额度组。",
      ignite_now: "立即点火",
      ignite_confirm: "立即向 {0} 发送一次点火请求？5 小时窗口没在计时时，这会开始一个新窗口；已在计时时不改变它。",
      ignited: "{0} 点火成功",
      ev_ignite: "点火成功", ev_ignite_manual: "手动点火", ev_ignite_failed: "点火失败", ev_ignite_paused: "点火暂停", ev_model_refused: "模型被拒",
      ev_cooldown_stale: "冷却未解除", ev_plan_change: "套餐变化", ev_notify: "已推送", ev_notify_failed: "推送失败", ev_codex_reset: "重置信号", ev_agy_reset: "重置信号", ev_error: "错误",
      ev_ignited: "{0} · 下次重置 {1}",
      ev_retry: "{0}后重试：{1}", ev_retry_cooldown: "CPA 冷却结束，{0}后重试：{1}", ev_retry_slot: "下一个点火时刻 {0} 重试：{1}", ev_retry_unknown: "重试时间未知：{1}",
      ev_seconds: "{0} 秒", ev_minutes: "{0} 分钟",
      ev_paused: "暂停到 {0}：{1}",
      ev_paused_auth: "暂停，等待更新凭证：{0}", ev_paused_suspended: "暂停，账号已停用：{0}",
      ev_refused: "{0} 被上游拒绝，改用 {1}，{2} 小时内不再尝试",
      ev_notify_failed_detail: "{0}：{1}",
      ev_cooldown: "额度已恢复，CPA 仍冷却到 {0}",
      ev_codex_sent: "已发送 {0} 条通知",
      ev_reset: "额度重置", ev_exhausted: "额度耗尽", ev_credential_invalid: "凭证失效", ev_credential_suspended: "账号停用",
      ev_credential_rate_limited: "被限流", ev_credential_restored: "凭证恢复", ev_notify_quota: "额度提醒", ev_notify_reminder: "重置提醒",
      ev_window_left: "{0} · 剩余 {1}", ev_window_next: "{0} · 剩余 {1} · 下次重置 {2}", ev_window_due: "{0} · 剩余 {1} · {2} 重置",
      ev_limited_until: "{0} · 限流到 {1}", ev_ignite_paused_note: "{0} · 点火已暂停", ev_ignite_paused_until: "{0} · 点火暂停到 {1}", ev_appeal: "申诉", ev_source_ignite: "点火时确认", ev_source_query: "额度查询时确认",
      ev_show_5h: "显示 5 小时重置", ev_show_5h_count: "显示 5 小时重置（{0}）",
      resets: "重置", reset_source: "重置来源", reset_all: "全部", reset_time: "时间", reset_scope: "重置范围", reset_confidence: "置信度",
      reset_hint: "来自 Did Codex Reset 和 Agy Reset，不代表你的账号已重置。",
      reset_pending_state: "待重置", reset_completed_state: "已重置", reset_credited: "已到账", reset_credit_due: "待到账", reset_elapsed_state: "已过期未确认", reset_unknown_state: "未确认",
      reset_by: "{0} 前", reset_due: "还有 {0}", reset_opens: "距窗口开始 {0}", reset_closes: "距窗口结束 {0}",
      reset_posted: "{0} 发布", reset_details: "详情", reset_post: "查看原帖",
      reset_more: "显示更多", reset_none: "暂无重置记录", reset_error: "{0} 加载失败，请稍后重试。",
      no_events: "暂无事件", collapse: "收起", show_more: "显示更多（共 {0} 条）",
      failed: "失败：{0}",
      range_h: "{0} 小时", range_d: "{0} 天", range_mo: "{0} 个月",
      overview_aria: "各额度剩余百分比总览",
      ignition_lane: "点火", lane_ok: "{0} 成功", lane_failed: " · {0} 失败",
      total: "合计", total_suffix: " 合计", estimated_suffix: "（估算）", more_accounts: "　… 另 {0} 个账号",
      pooled_note: "{0} 个账号合计",
      stat_total: "合计", stat_current: "当前", stat_pace: "匀速", stat_diff: "差值", stat_to_reset: "距重置",
      projected_5h: "按当前速度", projected_7d: "按本周期日均",
      legend_projection_5h: "按当前速度的延长线", legend_projection_7d: "按本周期日均的延长线", legend_hatch: "无数据或尚未到来",
      detail_aria: "{0} 剩余百分比",
      detail_keys: "按左右方向键查看各时刻的数值",
      passive_sample: "（被动）", active_sample: "（主动）",
      quota_reset: "额度重置",
      loading: "加载中…", no_history: "这个范围内还没有额度数据。",
      history_failed: "读取历史失败：{0}",
      tz_config: "配置中指定", tz_cpa: "跟随 CPA 服务器",
      tz_note: "通知和页面中的时间使用 {0}，{1}。",
      save_failed: "保存失败：{0}",
      management_key_refused: "这是 CPA 管理密钥，未保存。请填写 access.api-keys 中的 key",
      api_key_refused: "CPA 不接受这个 key，未保存。请填写 access.api-keys 中的 key",
      load_failed: "加载失败：{0}", retry: "重试",
      stale_notice: "与插件的连接中断，数据停在 {0}。", reload: "重新加载",
      bad_response: "服务返回的不是 Lamplighter 的数据", request_timed_out: "请求超时",
      refreshed_all: "已刷新全部额度", test_sent: "测试通知已发送",
      level_full: "满", level_high: "高", level_medium: "中", level_low: "低", level_empty: "空",
      inactive: "已停用", inactive_suffix: "（已停用）", stat_last: "最后读数",
      legend_inactive: "已停用：账号不再报告这个窗口，保留到最后一个数据点移出所选范围",
      drag_handle: "拖动调整顺序",
      order_failed: "账号顺序保存失败：{0}",
      view_nav: "页面", advanced: "高级",
      notify_channels: "通知渠道", webhook_advanced: "高级：请求方法、请求头、请求体和成功条件", alert_rules: "提醒规则",
      ignition_off: "自动点火已关闭，这些设置暂不生效。",
      ignition_models_hint: "选择点火模型需要“高级”中的模型列表 API key。",
      monitor_hint: "勾选要监控额度的服务。取消勾选的额度组不在额度页显示，也不发送额度通知。",
      save_saved: "已保存", save_saving: "保存中…",
      save_field_failed: "✕ {0}保存失败", save_failure_reason: "：{0}", save_failed_compact: "✕ 保存失败", save_more_failed: "（另有 {0} 项失败）", save_order: "排序",
      save_waiting: "已保存，等待生效", save_applied: "已生效", save_unconfirmed: "未确认生效",
      save_applied_verified: "已生效，验证通过", save_applied_unverified: "已生效，未能验证：{0}", network_error: "网络错误",
      mask_on: "打码账号", mask_off: "显示账号", account_n: "账号 {0}",
      weekdays: "周日,周一,周二,周三,周四,周五,周六",
      snapshot_card: "复制这张卡片的截图", snapshot_cards: "复制所有卡片的截图", snapshot_detail: "复制曲线详情图的截图",
      snapshot_copied: "已复制截图", snapshot_failed: "截图复制失败：{0}", snapshot_unsupported: "当前浏览器不支持复制图片",
      mcp_hint: "AI 客户端（如 Claude Code）可以通过 MCP 查询额度、历史和事件，并刷新额度。",
      mcp_enabled: "启用 MCP 接口", mcp_listen: "监听地址", mcp_key: "密钥", mcp_key_unset: "未设置",
      mcp_show: "显示", mcp_hide: "隐藏", copy: "复制", copied: "已复制", copy_failed: "无法复制，请手动选择文本复制",
      mcp_generate: "生成新密钥", mcp_regenerate_confirm: "生成新密钥？旧密钥会立即失效，使用它的客户端需要换成新密钥。",
      mcp_status: "状态", mcp_unknown: "未知", mcp_running: "运行中", mcp_stopped: "未启动",
      mcp_public_url: "对外地址（可选）",
      mcp_public_url_invalid: "对外地址须为 http 或 https 地址，不能含空格、? 或 #；下面的配置暂用监听地址。",
      mcp_public_hint: "对外开放时请使用反向代理并配置 HTTPS，然后在这里填写对外地址，下面的配置随之更新。这个地址只保存在当前浏览器。",
      mcp_snippets: "客户端配置", mcp_claude: "Claude Code", mcp_json: "通用 JSON", mcp_stdio: "只支持 stdio 的客户端（mcp-remote）",
      mcp_no_key: "先生成密钥，配置中的 <key> 会换成实际的密钥。", mcp_error: "MCP 接口未启动：{0}"
    },
    en: {
      app_sub: "", repo_hint: "View on GitHub",
      update_hint: "v{0} is available; update it in the CPA plugin store",
      key_title: "Management key required",
      key_hint: "If you checked \"remember password\" when signing in to the Management Center, this page uses that key. Otherwise enter it here; it is kept in this tab only.",
      key_placeholder: "CPA management key",
      key_submit: "OK",
      key_invalid: "The management key is not valid. Enter it again.",
      key_format: "The management key can only contain English letters, digits and symbols.",
      refresh_all: "Refresh all",
      quota: "Quota",
      ignition: "Ignition",
      ignition_rules: "Ignition rules", chart_guide: "Chart guide",
      today: "Today", tomorrow: "Tomorrow",
      col_group: "Quota group", col_next: "Next ignition", col_reset: "Current reset", col_last: "Last success", col_model: "Model", col_status: "Status",
      chart_title: "Quota history", chart_window: "Quota window", chart_range: "Time range", chart_sort: "Order",
      quota_5h: "5-hour quota", quota_7d: "7-day quota",
      sort_default: "Default order", sort_low: "Lowest first",
      no_data: "No data",
      legend_ignited: "● ignition succeeded; ×n marks several targets at the same time",
      legend_failed: "✕ an ignition failed",
      legend_reset: "↻ reset",
      pace_reference: "Even pace",
      pace_extended: "Even pace (extended back)",
      legend_pace_extended: "Even pace extended back to the cycle start, counted back from the reset where the start is unknown",
      legend_pooled: "Services with several accounts show their total; click a row for details, and click ▸ or the row again to list the accounts",
      legend_band: "Shade: the lowest to the highest account",
      legend_estimated: "Missing stretches are estimated from the readings and reset times",
      data_table: "Data table",
      col_quota: "Quota", col_account: "Account", col_latest: "Latest", col_min: "Lowest", col_max: "Highest", col_samples: "Samples", col_to_reset: "Until reset",
      events: "Events",
      settings: "Settings",
      bark_url: "Bark push URL", bark_group: "Bark group",
      webhook_url: "Webhook URL", webhook_method: "Method", webhook_headers: "Headers (one per line)", webhook_body: "Body",
      webhook_body_placeholder: "Empty sends the built-in JSON message",
      webhook_success: "Success condition (optional)", webhook_success_hint: "The JSON response must contain these fields and values for the delivery to count; empty checks only the HTTP status",
      webhook_hint: "The URL, headers and body can use placeholders: {{title}} {{body}} {{text}} {{url}} {{priority}} {{kind}} {{label}} {{time}}. See the README for each service.",
      headers_invalid: "One header per line, as Name: value", json_invalid: "Enter a JSON object, such as {\"code\":0}",
      test_notify: "Send test", test_notify_hint: "Sends to every configured channel once the settings just changed are in effect",
      test_waiting: "Waiting for the plugin to apply the new settings…", test_not_applied: "The new settings are not in effect yet, so the test was not sent",
      test_ok: "{0}: sent", test_failed: "{0}: failed, {1}", test_response: "Response: {0}",
      test_unchecked: "Only the HTTP status was checked. Feishu, DingTalk, WeCom and similar services answer 200 on failure too, so check that the message arrived or set a success condition.",
      test_some_failed: "Some channels failed the test", test_all_failed: "The test notification failed",
      thresholds: "Alert thresholds", remaining_le: "Remaining ≤",
      threshold_notice: "Notice", threshold_low: "Low", threshold_critical: "Critical",
      thresholds_hint: "One notification when quota drops to each threshold, and one more when it runs out. The thresholds must not increase from first to third; the first two also set the colors of the bars and the chart.",
      thresholds_order: "Thresholds must satisfy Notice ≥ Low ≥ Critical; not saved",
      window_5h: "5-hour window", window_7d: "7-day window",
      recovery_notify: "Notify when quota recovers", reset_reminder: "Remind before resets",
      recovery_notify_5h: "Notify when quota recovers · 5-hour window", recovery_notify_7d: "Notify when quota recovers · 7-day window",
      reset_reminder_5h: "Remind before resets · 5-hour window", reset_reminder_7d: "Remind before resets · 7-day window",
      reminder_hours: "Hours before",
      reminder_hours_5h: "Remind before resets · Hours before · 5-hour window", reminder_hours_7d: "Remind before resets · Hours before · 7-day window",
      hours_empty: "Enter at least one number of hours. To stop reminders, choose Off", hours_too_many: "Enter at most 3 numbers of hours",
      hours_invalid_5h: "Enter hours from 0.5 to 4.5, separated by commas", hours_invalid_7d: "Enter hours from 1 to 167, separated by commas",
      mode_off: "Off", recovery_all: "Always", recovery_after_critical: "If critical",
      reminder_all: "Always", reminder_has_remaining: "If left",
      mode_off_title: "Off", recovery_all_title: "Notify at every reset", recovery_after_critical_title: "After the remaining quota falls to or below the Critical threshold, notify once at the next reset",
      reminder_all_title: "Remind before every reset", reminder_has_remaining_title: "Remind only when more than the Critical threshold is left",
      notify_modes_hint: "\"If critical\": after the remaining quota falls to or below the Critical threshold, notify once at the next reset. \"If left\": remind only when more than the Critical threshold is left. Reminders are sent at the times in \"Hours before\"; enter 1 to 3, separated by commas, and each is sent once per cycle. Recovery notifications include what was left of the ended cycle, from the query 30 seconds before every reset.",
      quota_queries: "Quota queries",
      models_api_key: "Model list API key",
      models_api_key_hint: "The plugin reads CPA's model list with this key to pick ignition models; without ignition it can stay empty. Create a dedicated key in CPA's access.api-keys rather than using the management key.",
      poll_interval: "Query interval (s)", request_timeout: "Request timeout (s)", history_retention: "History retention (days)",
      passive_skip: "Passive data window (s)", passive_skip_max: "Longest skip (min)",
      passive_skip_hint: "Accounts with passive data within this time before a slot skip that active query; 0 queries every time.",
      ignition_enabled: "Enable ignition",
      ignition_enable_hint: "Ignition runs every 5 hours from the first one. A missed ignition time is not made up for; ignition waits for the next one.",
      start_hour: "First ignition (hour)", end_hour: "Last ignition no later than (hour)",
      ignition_slots: "Ignition times: {0} ({1})",
      ignition_advanced: "Advanced: delay after reset, retry after failure and transient error limit",
      grace: "Delay after reset (s)", failure_retry: "Retry after failure (s)", max_transient: "Transient error limit",
      services: "Services", col_service: "Service", col_ignition_model: "Ignition model",
      monitor_service: "Monitor {0}", ignite_service: "Ignite {0}", model_auto: "Auto: {0}",
      ignite_groups: "{0} ignition groups", no_ignition: "No ignition", list_or: " or ",
      shown_groups: "Quota groups shown",
      codex_reset_enabled: "Forward Codex reset signals published by Did Codex Reset",
      agy_reset_enabled: "Forward Antigravity reset signals published by Agy Reset",
      reset_pending: "When first turned on, send the pending schedule",
      chart_prefs: "Quota chart", remember_chart_filters: "Remember the window, range and order",
      remember_chart_filters_hint: "This browser remembers the quota window, time range and order last chosen in the quota history. When off, the page opens with the default choices.",
      remember_chart_expanded: "Remember expanded groups",
      remember_chart_expanded_hint: "This browser remembers the multi-account groups expanded in the quota history, one set for the 5-hour and 7-day quotas. When off, the page opens with the groups collapsed.",
      save_hint: "Changes save to CPA's config.yaml automatically, and the plugin applies them within a few seconds. Text and numbers save when you leave the field or press Enter. Save results appear beside section headings or advanced group legends.",
      language_note: "Notifications use the Management Center language from the last time this page was opened, now {0}.",
      lang_zh: "中文", lang_en: "English",
      due: "due", minutes: "{0} min", hours_minutes: "{0} h {1} min", days: "{0} days",
      soon: "soon", in_time: "in {0}", just_now: "just now", ago: "{0} ago",
      reset_now: "reset",
      state_disabled: "Disabled", state_starting: "Starting", state_running: "Running",
      last_poll: "last query {0} ({1})", next_poll: "next {0} ({1})",
      config_error: "The config cannot be parsed; the previous config stays in use: {0}",
      models_error: "Model list unavailable: {0}",
      notify_off: "No Bark push URL or webhook URL is set, so notifications are off.",
      notify_error: "The webhook settings are invalid, so the webhook is off: {0}",
      no_models_key: "No model list API key is set, so ignition cannot pick a model.",
      remaining_aria: "{0} {1} remaining",
      source_passive: "passive", source_active: "active", updated: "updated {0}",
      no_accounts: "No {0} credentials to monitor.",
      first_query: "The first query runs about 20 seconds after CPA starts.",
      refresh: "Refresh", refreshed: "Refreshed {0}",
      account_settings: "Accounts", rename: "Name",
      rename_hint: "Names are saved as the first line of the CPA credential note; other lines are kept. Leave the name empty to distinguish accounts by email. Clearing a name on a multiline note requires confirmation to delete the whole note.",
      account_order_hint: "Drag a handle to set the default order of quota cards and charts; press Esc during a drag to cancel.",
      account_name_aria: "Name of {0}", account_weight_aria: "Weight of {0}", weight_default: "Plan default: {0}",
      rename_clear_note: "The note of this account has more lines. Clearing the name deletes the whole note. Continue?",
      weight: "Weight", weight_hint: "For services with several accounts, the total averages their remaining quota by weight. Weights must be above 0 and may have decimals; an empty field uses the plan default shown in it.",
      weight_invalid: "The weight must be a number above 0",
      cooldown_stale: "Quota is back, but CPA cools this account down until {0} and rejects requests and ignition until then. Clear the cooldown in the CPA Management Center.",
      cooldown: "CPA cooldown until {0} ({1})",
      blocked_5h: "5-hour quota used up", blocked_7d: "7-day quota used up", blocked_other: "{0} quota used up",
      blocked_until: "Ignition resumes after the reset at {0}", blocked_wait: "Ignition resumes when the quota recovers",
      paused_until: "Paused until {0}", failures: "{0} failures", rolling: "Window not started", normal: "Normal",
      suspended: "Suspended", suspended_note: "Once the suspension is lifted, use Ignite now; a successful ignition clears the suspended mark. Refreshing the quota alone does not.",
      suspended_note_query: "Once the suspension is lifted, the next successful quota query clears the suspended mark. Use Refresh to query now.",
      suspended_note_setup: "Once the suspension is lifted, only a successful ignition clears the suspended mark; refreshing the quota alone does not. Ignite now is available once ignition is on and a quota group with a 5-hour window is selected.",
      ignition_note: "Sends each target one request per slot. A request during a running 5-hour window leaves its reset time unchanged. If the reset plus {0} seconds falls within 9 minutes after the slot starts, the request waits until then. If the 5-hour quota is used up, slots before the reset are skipped. After 10 minutes without success, ignition waits for the next slot.",
      no_targets: "No quota group has ignition enabled.",
      ignite_now: "Ignite now",
      ignite_confirm: "Send an ignition request to {0} now? It starts a new 5-hour window when none is running, and leaves a running one as it is.",
      ignited: "{0} ignited",
      ev_ignite: "Ignited", ev_ignite_manual: "Manual ignition", ev_ignite_failed: "Ignition failed", ev_ignite_paused: "Ignition paused", ev_model_refused: "Model refused",
      ev_cooldown_stale: "Cooldown not cleared", ev_plan_change: "Plan changed", ev_notify: "Notified", ev_notify_failed: "Notification failed", ev_codex_reset: "Reset signal", ev_agy_reset: "Reset signal", ev_error: "Error",
      ev_ignited: "{0} · next reset {1}",
      ev_retry: "Retrying in {0}: {1}", ev_retry_cooldown: "Retrying when the CPA cooldown ends, in {0}: {1}", ev_retry_slot: "Retrying at the next ignition time, {0}: {1}", ev_retry_unknown: "Retry time unknown: {1}",
      ev_seconds: "{0} s", ev_minutes: "{0} min",
      ev_paused: "Paused until {0}: {1}",
      ev_paused_auth: "Paused until the credential is updated: {0}", ev_paused_suspended: "Paused, account suspended: {0}",
      ev_refused: "{0} was refused upstream; used {1}, not tried again for {2} hours",
      ev_notify_failed_detail: "{0}: {1}",
      ev_cooldown: "Quota is back, but CPA cools down until {0}",
      ev_codex_sent: "Sent {0} notifications",
      ev_reset: "Quota reset", ev_exhausted: "Quota exhausted", ev_credential_invalid: "Credential invalid", ev_credential_suspended: "Account suspended",
      ev_credential_rate_limited: "Rate limited", ev_credential_restored: "Credential restored", ev_notify_quota: "Quota alert", ev_notify_reminder: "Reset reminder",
      ev_window_left: "{0} · {1} left", ev_window_next: "{0} · {1} left · next reset {2}", ev_window_due: "{0} · {1} left · resets {2}",
      ev_limited_until: "{0} · limited until {1}", ev_ignite_paused_note: "{0} · ignition paused", ev_ignite_paused_until: "{0} · ignition paused until {1}", ev_appeal: "Appeal", ev_source_ignite: "Confirmed by ignition", ev_source_query: "Confirmed by a quota query",
      ev_show_5h: "Show 5-hour resets", ev_show_5h_count: "Show 5-hour resets ({0})",
      resets: "Resets", reset_source: "Reset source", reset_all: "All", reset_time: "Time", reset_scope: "Scope", reset_confidence: "Confidence",
      reset_hint: "Did Codex Reset and Agy Reset report public signals, not the status of your account.",
      reset_pending_state: "Scheduled", reset_completed_state: "Completed", reset_credited: "Credited", reset_credit_due: "Scheduled", reset_elapsed_state: "Expired, unconfirmed", reset_unknown_state: "Unconfirmed",
      reset_by: "By {0}", reset_due: "In {0}", reset_opens: "Opens in {0}", reset_closes: "Ends in {0}",
      reset_posted: "{0} (posted)", reset_details: "Details", reset_post: "Original post",
      reset_more: "Show more", reset_none: "No resets yet", reset_error: "Could not load {0}. Try again later.",
      no_events: "No events yet", collapse: "Show less", show_more: "Show more ({0} in total)",
      failed: "Failed: {0}",
      range_h: "{0}h", range_d: "{0}d", range_mo: "{0} month",
      overview_aria: "Remaining quota overview",
      ignition_lane: "Ignition", lane_ok: "{0} succeeded", lane_failed: " · {0} failed",
      total: "Total", total_suffix: " total", estimated_suffix: " (estimated)", more_accounts: "　… {0} more accounts",
      pooled_note: "Total of {0} accounts",
      stat_total: "Total", stat_current: "Now", stat_pace: "Even pace", stat_diff: "Difference", stat_to_reset: "Until reset",
      projected_5h: "At the current rate", projected_7d: "At this cycle's daily average",
      legend_projection_5h: "Projection at the current rate", legend_projection_7d: "Projection at this cycle's daily average", legend_hatch: "No data, or not yet",
      detail_aria: "{0} remaining percent",
      detail_keys: "Use the left and right arrow keys to step through the values",
      passive_sample: " (passive)", active_sample: " (active)",
      quota_reset: "quota reset",
      loading: "Loading…", no_history: "No quota data in this range yet.",
      history_failed: "Could not read the history: {0}",
      tz_config: "set in the config", tz_cpa: "following the CPA server",
      tz_note: "Notifications and this page show times in {0}, {1}.",
      save_failed: "Could not save: {0}",
      management_key_refused: "This is the CPA management key, so it was not saved. Enter a key from access.api-keys",
      api_key_refused: "CPA does not accept this key, so it was not saved. Enter a key from access.api-keys",
      load_failed: "Could not load: {0}", retry: "Retry",
      stale_notice: "Lost the connection to the plugin; the data stands as of {0}.", reload: "Reload",
      bad_response: "The server did not answer with Lamplighter data", request_timed_out: "The request timed out",
      refreshed_all: "Refreshed all quota", test_sent: "Test notification sent",
      level_full: "Full", level_high: "High", level_medium: "Medium", level_low: "Low", level_empty: "Empty",
      inactive: "Inactive", inactive_suffix: " (inactive)", stat_last: "Last reading",
      legend_inactive: "Inactive: the account no longer reports this window; it shows until its last sample leaves the range",
      drag_handle: "Drag to reorder",
      order_failed: "Could not save the account order: {0}",
      view_nav: "Page", advanced: "Advanced",
      notify_channels: "Notification channels", webhook_advanced: "Advanced: method, headers, body and success condition", alert_rules: "Alert rules",
      ignition_off: "Ignition is off, so these settings do not apply for now.",
      ignition_models_hint: "Picking ignition models needs the model list API key under Advanced.",
      monitor_hint: "Check the services whose quota to monitor. Unchecked quota groups do not show on the quota page and send no quota notifications.",
      save_saved: "Saved", save_saving: "Saving…",
      save_field_failed: "✕ {0} save failed", save_failure_reason: ": {0}", save_failed_compact: "✕ Save failed", save_more_failed: " ({0} more failed)", save_order: "Order",
      save_waiting: "Saved; waiting to take effect", save_applied: "In effect", save_unconfirmed: "Not confirmed in effect",
      save_applied_verified: "In effect; CPA accepts the key", save_applied_unverified: "In effect, but could not verify: {0}", network_error: "network error",
      mask_on: "Blur accounts", mask_off: "Show accounts", account_n: "Account {0}",
      weekdays: "Sun,Mon,Tue,Wed,Thu,Fri,Sat",
      snapshot_card: "Copy a screenshot of this card", snapshot_cards: "Copy a screenshot of all cards", snapshot_detail: "Copy a screenshot of the detail chart",
      snapshot_copied: "Screenshot copied", snapshot_failed: "Could not copy the screenshot: {0}", snapshot_unsupported: "This browser cannot copy images",
      mcp_hint: "AI clients such as Claude Code can read quota, history and events and refresh quota over MCP.",
      mcp_enabled: "Enable the MCP endpoint", mcp_listen: "Listen address", mcp_key: "Key", mcp_key_unset: "Not set",
      mcp_show: "Show", mcp_hide: "Hide", copy: "Copy", copied: "Copied", copy_failed: "Could not copy; select the text and copy it",
      mcp_generate: "Generate new key", mcp_regenerate_confirm: "Generate a new key? The old key stops working at once, and clients using it need the new one.",
      mcp_status: "Status", mcp_unknown: "Unknown", mcp_running: "Running", mcp_stopped: "Not running",
      mcp_public_url: "Public address (optional)",
      mcp_public_url_invalid: "The public address must be an http or https address without spaces, ? or #. The configs below use the listen address.",
      mcp_public_hint: "To open it to other machines, put a reverse proxy with HTTPS in front and enter its address here; the configs below follow it. The address is kept in this browser only.",
      mcp_snippets: "Client configuration", mcp_claude: "Claude Code", mcp_json: "Generic JSON", mcp_stdio: "stdio-only clients (mcp-remote)",
      mcp_no_key: "Generate a key first; it replaces <key> in the configs.", mcp_error: "The MCP endpoint is not running: {0}"
    }
  };

  var lang = "zh";

  function translate(key) {
    var text = (I18N[lang] && I18N[lang][key] !== undefined) ? I18N[lang][key] : (I18N.zh[key] !== undefined ? I18N.zh[key] : key);
    for (var i = 1; i < arguments.length; i++) text = text.split("{" + (i - 1) + "}").join(String(arguments[i]));
    return text;
  }

  // The language follows the Management Center: the lang attribute of the
  // parent page, which it updates on every switch, or the language it stored
  // when the page is opened on its own. Chinese variants show Chinese and
  // every other language English.
  function centerLanguage() {
    var root = parentRoot();
    var value = root ? root.getAttribute("lang") || "" : "";
    if (!value) {
      try {
        var raw = localStorage.getItem("cli-proxy-language") || "";
        try {
          var parsed = JSON.parse(raw);
          value = (parsed && parsed.state && parsed.state.language) || (parsed && parsed.language) || (typeof parsed === "string" ? parsed : "");
        } catch (e) { value = raw; }
      } catch (e) { /* no storage */ }
    }
    if (!value) value = navigator.language || "";
    return /^zh/i.test(value) ? "zh" : "en";
  }

  function applyStaticText() {
    document.documentElement.lang = lang === "zh" ? "zh-CN" : "en";
    [["data-i18n", null], ["data-i18n-placeholder", "placeholder"], ["data-i18n-title", "title"], ["data-i18n-aria-label", "aria-label"]].forEach(function (pair) {
      Array.prototype.forEach.call(document.querySelectorAll("[" + pair[0] + "]"), function (node) {
        var text = translate(node.getAttribute(pair[0]));
        if (pair[1]) node.setAttribute(pair[1], text);
        else node.textContent = text;
      });
    });
  }

  var languageApplied = false;
  function applyLanguage() {
    var next = centerLanguage();
    if (languageApplied && next === lang) return;
    lang = next;
    languageApplied = true;
    applyStaticText();
    renderSaveStates();
    renderRangeButtons();
    renderMaskButton();
    renderCardsSnapshot();
    if (loadState && loadState.state && !$("load-section").hidden) renderLoadCard();
    if (status) {
      renderStatus();
      $("timezone-note").textContent = timezoneText();
      renderIgnitionSlots();
      reportLanguage();
    }
    if (status && history) renderChart();
  }

  // Notifications are sent without a page open, so the page tells the
  // plugin which language to use; it keeps the last one reported.
  var reportingLanguage = false;
  function reportLanguage() {
    if (!status || status.language === lang || reportingLanguage) return;
    reportingLanguage = true;
    api("POST", API + "/language", { language: lang }).then(function (data) {
      if (data.status) useStatus(data.status);
    }).catch(function () { /* retried on the next status refresh */ }).then(function () { reportingLanguage = false; });
  }

  function renderLanguageNote() {
    $("language-note").textContent = translate("language_note", translate("lang_" + (status.language || "zh")));
  }

  // With "remember password" on, the Management Center stores the key in
  // localStorage, XOR-obfuscated with the host (v2) or host and user agent (v1).
  // Unprefixed plaintext JSON is also supported.
  function centerKey() {
    try {
      var raw = localStorage.getItem("cli-proxy-auth");
      if (!raw) return "";
      var legacy = raw.indexOf("enc::v1::") === 0;
      var prefix = legacy ? "enc::v1::" : "enc::v2::";
      if (raw.indexOf(prefix) === 0) {
        var data = atob(raw.slice(prefix.length));
        var mask = new TextEncoder().encode("cli-proxy-api-webui::secure-storage|" + location.host + (legacy ? "|" + navigator.userAgent : ""));
        var bytes = new Uint8Array(data.length);
        for (var i = 0; i < data.length; i++) bytes[i] = data.charCodeAt(i) ^ mask[i % mask.length];
        raw = new TextDecoder().decode(bytes);
      }
      var parsed = JSON.parse(raw);
      var stored = parsed && parsed.state ? parsed.state : parsed;
      return stored && typeof stored.managementKey === "string" ? stored.managementKey : "";
    } catch (e) {
      return "";
    }
  }

  // timeout, in milliseconds, aborts a request that takes longer; so does
  // signal, an AbortSignal, when it aborts.
  function api(method, path, body, timeout, signal) {
    var sentKey = key;
    var opts = { method: method, headers: { "Authorization": "Bearer " + key, "Accept": "application/json" } };
    if (body !== undefined) {
      opts.headers["Content-Type"] = "application/json";
      opts.body = JSON.stringify(body);
    }
    var timer = null, expired = false;
    if ((timeout || signal) && window.AbortController) {
      var abort = new AbortController();
      opts.signal = abort.signal;
      if (timeout) timer = setTimeout(function () { expired = true; abort.abort(); }, timeout);
      if (signal && signal.aborted) abort.abort();
      else if (signal) signal.addEventListener("abort", function () { abort.abort(); });
    }
    var done = function () { clearTimeout(timer); };
    var timedOut = function (err) {
      throw expired ? new Error(translate("request_timed_out")) : err;
    };
    return fetch(path, opts).then(function (res) {
      return res.json().catch(function (err) {
        // A body cut off by the timeout is no answer. A success whose body
        // is not JSON, such as the login page of a proxy, is not one either.
        if (opts.signal && opts.signal.aborted) throw err;
        if (res.ok) throw new Error(translate("bad_response"));
        return {};
      }).then(function (data) {
        if (!data || typeof data !== "object") data = res.ok ? null : {};
        if (!data) throw new Error(translate("bad_response"));
        if (res.status === 401) {
          if (sentKey === key) askForKey(translate("key_invalid"));
          throw new Error("unauthorized");
        }
        if (!res.ok) throw new Error(data.error || data.message || ("HTTP " + res.status));
        return data;
      });
    }).catch(timedOut).then(function (data) { done(); return data; }, function (err) { done(); throw err; });
  }

  // A key a request header can carry: printable ASCII, spaces inside
  // included (the ends are trimmed). The browser refuses to send others,
  // such as one pasted with Chinese text, without a 401.
  function validKey(value) { return /^[\x20-\x7e]+$/.test(value); }

  // A page that has taken anything from a key (pagePrepared) never takes
  // another one: it loads anew, which drops the requests of the old key
  // still under way with all they could change. The stored key stays, so
  // the reloaded page asks with the reason. A page that has taken nothing
  // shows the key form. Either way the load under way is cancelled, so it
  // does not show the page meanwhile.
  function askForKey(message) {
    cancelLoad();
    hideContent();
    if (pagePrepared) {
      location.reload();
      return;
    }
    key = "";
    try { sessionStorage.removeItem(KEY_STORE); } catch (err) {}
    setLoadState("");
    $("key-section").hidden = false;
    $("key-error").hidden = !message;
    $("key-error").textContent = message || "";
  }

  // The buttons of the cards and of the ignition table are drawn anew with
  // every status. Their state is kept by action, such as "ignite:<target>"
  // or "refresh:<auth_index>": the button drawn last (button) and a request
  // under way (busy, see runAction).
  var actions = {};

  var toastTimer = null;
  function toast(message) {
    var node = $("toast");
    clear(node);
    maskedNodes(message).forEach(function (child) { node.appendChild(child); });
    node.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () { node.hidden = true; }, 5000);
  }

  // The status names a time zone only when the config sets one; without
  // one it says "Local", the time zone of the CPA process.
  function zoneSet(st) {
    return !!(st && st.timezone && st.timezone !== "Local");
  }

  // Times are shown in the plugin's time zone, like notifications. A
  // configured zone takes the offset it has at time t (now when t is not
  // given), so a time across a daylight saving change, as a retry at the
  // next ignition time, reads as the clock will show then. The status gives
  // the plugin's offset now (utc_offset_seconds), used without a configured
  // zone and when the browser does not know the zone, as "UTC+8" of
  // timezone_offset_hours. zones keeps the format of each zone, null for one
  // the browser does not know, so that each zone is tried once.
  function offsetSeconds(t) {
    var at = t ? t.getTime() : Date.now();
    if (zoneSet(status)) {
      var zones = offsetSeconds.zones || (offsetSeconds.zones = Object.create(null));
      if (zones[status.timezone] === undefined) {
        try {
          zones[status.timezone] = new Intl.DateTimeFormat("en-US", {
            timeZone: status.timezone, hourCycle: "h23", year: "numeric", month: "numeric", day: "numeric", hour: "numeric", minute: "numeric", second: "numeric",
          });
        } catch (e) {
          zones[status.timezone] = null;
        }
      }
      var format = zones[status.timezone];
      if (format && typeof format.formatToParts === "function" && isFinite(at)) {
        var parts = {};
        format.formatToParts(new Date(at)).forEach(function (part) { parts[part.type] = Number(part.value); });
        var wall = Date.UTC(parts.year, parts.month - 1, parts.day, parts.hour % 24, parts.minute, parts.second);
        var zoned = Math.round((wall - Math.floor(at / 1000) * 1000) / 1000);
        if (isFinite(zoned)) return zoned;
      }
    }
    var value = status ? Number(status.utc_offset_seconds) : NaN;
    return isFinite(value) ? value : -(t || new Date()).getTimezoneOffset() * 60;
  }

  function parseTime(value) {
    if (!value) return null;
    var t = new Date(value);
    if (isNaN(t.getTime()) || t.getUTCFullYear() < 2000) return null;
    return t;
  }

  function pad(n) { return (n < 10 ? "0" : "") + n; }

  function shifted(t) { return new Date(t.getTime() + offsetSeconds(t) * 1000); }

  function fmtDateTime(t) {
    if (!t) return "—";
    var s = shifted(t);
    return pad(s.getUTCMonth() + 1) + "/" + pad(s.getUTCDate()) + " " + pad(s.getUTCHours()) + ":" + pad(s.getUTCMinutes());
  }

  // A time ahead with its weekday, for resets and the next ignition.
  function fmtDateTimeDay(t) {
    if (!t) return "—";
    var s = shifted(t);
    return pad(s.getUTCMonth() + 1) + "/" + pad(s.getUTCDate()) + " " + translate("weekdays").split(",")[s.getUTCDay()] + " " +
      pad(s.getUTCHours()) + ":" + pad(s.getUTCMinutes());
  }

  function fmtClock(t) {
    var s = shifted(t);
    return pad(s.getUTCHours()) + ":" + pad(s.getUTCMinutes());
  }

  function fmtDay(t) {
    var s = shifted(t);
    return pad(s.getUTCMonth() + 1) + "/" + pad(s.getUTCDate());
  }

  function fmtDuration(ms) {
    if (ms <= 0) return translate("due");
    var minutes = Math.round(ms / 60000);
    if (minutes < 60) return translate("minutes", minutes);
    var hours = Math.floor(minutes / 60);
    if (hours < 48) return translate("hours_minutes", hours, minutes % 60);
    return translate("days", Math.round(hours / 24));
  }

  function fmtIn(t) {
    if (!t) return "";
    var ms = t.getTime() - Date.now();
    if (ms < 60000) return translate("soon");
    return translate("in_time", fmtDuration(ms));
  }

  function fmtAgo(t) {
    if (!t) return "";
    var ms = Date.now() - t.getTime();
    if (ms < 60000) return translate("just_now");
    return translate("ago", fmtDuration(ms));
  }

  // Bars and the chart color quota in five levels: empty at 0% and full at
  // 100%, judged on the raw value, so 99.6% is not full; between them low,
  // medium and high, split by the first two notification thresholds, the
  // same split as the 🟡 and 🟠 notifications. Cards, chart bands, swatches,
  // tooltips and the legend all use quotaLevel.
  function quotaThresholds() {
    var cfg = status && status.config ? status.config : {};
    var notice = Number(cfg.notice_threshold), low = Number(cfg.low_threshold);
    return { notice: isFinite(notice) ? notice : 50, low: isFinite(low) ? low : 20 };
  }

  // A weighted average of full accounts can land a rounding error below 100.
  var LEVEL_EPSILON = 1e-6;

  function quotaLevel(remaining) {
    var t = quotaThresholds();
    if (remaining <= LEVEL_EPSILON) return "empty";
    if (remaining >= 100 - LEVEL_EPSILON) return "full";
    if (remaining <= t.low) return "low";
    if (remaining <= t.notice) return "medium";
    return "high";
  }

  function fmtCountdown(ms) {
    if (ms <= 0) return translate("reset_now");
    var minutes = Math.round(ms / 60000);
    if (minutes < 60) return minutes + "m";
    var hours = Math.floor(minutes / 60);
    if (hours < 24) return hours + "h " + pad(minutes % 60) + "m";
    return Math.floor(hours / 24) + "d " + (hours % 24) + "h";
  }

  function windowName(w) {
    if (w.short === "5h") return translate("window_5h");
    if (w.short === "7d") return translate("window_7d");
    return w.label;
  }

  // The providers come from the status API in display order.
  function providerList() { return (status && status.providers) || []; }

  function providerTitle(provider) {
    var hit = providerList().filter(function (p) { return p.id === provider; })[0];
    return hit ? hit.title : provider;
  }

  // "A、B 或 C" in Chinese, "A, B or C" in English.
  function listText(items) {
    if (items.length < 2) return items.join("");
    return items.slice(0, -1).join(lang === "zh" ? "、" : ", ") + translate("list_or") + items[items.length - 1];
  }

  function localized(text) { return text ? (lang === "zh" ? text.zh : text.en) : ""; }

  function badge(kind, text) {
    return el("span", { class: "badge badge-" + kind }, [el("span", { class: "badge-dot" }), document.createTextNode(text)]);
  }

  // ---- Account masking ----

  // The eye button in the header blurs every text that names an account,
  // for screenshots to share. The choice is kept in this browser, so each
  // computer keeps its own, and applies before the first render.
  // Text that names accounts carries SENSITIVE, which .mask-accounts
  // blurs; chart text in SVG gets the mask-blur filter instead. Masked,
  // title tooltips that name accounts are left out and labels for screen
  // readers number the accounts. Confirmations keep the names.
  var SENSITIVE = "account-sensitive";
  var MASK_STORE = "lamplighter-mask-accounts";
  var masked = false;
  try { masked = localStorage.getItem(MASK_STORE) === "1"; } catch (err) {}
  document.documentElement.classList.toggle("mask-accounts", masked);

  function accountAlias(index) { return translate("account_n", index + 1); }

  // The names that tell accounts apart: titles, emails, credential file
  // names, account names (the first line of note, whole where the title
  // cuts it) and group labels of the current accounts, the labels of
  // events, which keep the names of renamed and deleted accounts, and the
  // labels and pins of history series, which can name an account the
  // status does not list yet; without the provider and group names they
  // share. A name made of a shared name and the suffix of an account, such
  // as "Claude#rk" or "Claude / GPT#main", counts only by its suffix
  // ("#rk"), so masking blurs the suffix and leaves the service readable,
  // as in "Claude#rk" of a Claude account with several quota groups in the
  // chart's table and the detail heading. Longest first, so an email wins
  // over a part of it.
  // Every text drawn asks for the names, so they are kept until one of the
  // lists they come from is another array. Code that changes an entry of
  // these lists has to replace the list (see saveAccountName), or the page
  // would show the new name unmasked. Callers must not change the result.
  function accountSecrets() {
    var from = [status && status.providers, status && status.accounts, status && status.events, history && history.events, history && history.series];
    var kept = accountSecrets.kept;
    if (kept && kept.from.every(function (list, i) { return list === from[i]; })) return kept.names;
    var common = {}, found = {};
    providerList().forEach(function (p) { common[p.title] = true; common[p.id] = true; });
    var accounts = (status && status.accounts) || [];
    accounts.forEach(function (a) { (a.groups || []).forEach(function (g) { common[g.source_label] = true; }); });
    var add = function (name) {
      name = typeof name === "string" ? name.trim() : "";
      var at = name.indexOf("#");
      if (at > 0 && common[name.slice(0, at)]) name = name.slice(at);
      if (name.length >= 2 && !common[name]) found[name] = true;
    };
    accounts.forEach(function (a) {
      [a.title, a.email, a.name, String(a.note || "").split(/\r?\n/)[0]].forEach(function (name) { add(name); });
      (a.groups || []).forEach(function (g) { add(g.label); });
    });
    var past = [];
    ((status && status.events) || []).concat((history && history.events) || []).forEach(function (ev) { past.push(ev.label); });
    ((history && history.series) || []).forEach(function (s) {
      if (s.label !== s.source_label) past.push(s.label);
      past.push(s.auth_index);
    });
    past.forEach(function (name) { add(name); });
    var names = Object.keys(found).sort(function (a, b) { return b.length - a.length; });
    accountSecrets.kept = { from: from, names: names };
    return names;
  }

  function hasSecret(text) {
    text = String(text == null ? "" : text);
    return accountSecrets().some(function (name) { return text.indexOf(name) >= 0; });
  }

  // The text as nodes, with each account name in a SENSITIVE span. extra
  // lists more text to treat as account names.
  function maskedNodes(text, extra) {
    var rest = String(text == null ? "" : text), secrets = accountSecrets(), out = [];
    if (extra) {
      secrets = secrets.concat(extra.filter(function (name) { return typeof name === "string" && name.trim().length; }))
        .sort(function (a, b) { return b.length - a.length; });
    }
    while (rest) {
      var at = -1, hit = "";
      secrets.forEach(function (name) {
        var i = rest.indexOf(name);
        if (i >= 0 && (at < 0 || i < at)) { at = i; hit = name; }
      });
      if (at < 0) { out.push(document.createTextNode(rest)); break; }
      if (at) out.push(document.createTextNode(rest.slice(0, at)));
      out.push(el("span", { class: SENSITIVE, text: hit }));
      rest = rest.slice(at + hit.length);
    }
    return out;
  }

  // An SVG text that names an account, blurred while masked.
  function svgSensitive(node, always) {
    if (masked && (always || hasSecret(node.textContent))) node.setAttribute("filter", "url(#mask-blur)");
    return node;
  }

  // The header button and the eye buttons beside the screenshot buttons all
  // switch the same masking, so a screenshot needs no trip to the top.
  function drawMaskButton(button) {
    var label = translate(masked ? "mask_off" : "mask_on");
    button.setAttribute("aria-pressed", masked ? "true" : "false");
    button.setAttribute("title", label);
    button.setAttribute("aria-label", label);
    clear(button);
    var icon = svg("svg", { viewBox: "0 0 16 16", width: 16, height: 16, "aria-hidden": "true" });
    icon.appendChild(svg("path", { d: "M1.5 8s2.4-4.5 6.5-4.5S14.5 8 14.5 8s-2.4 4.5-6.5 4.5S1.5 8 1.5 8z" }));
    icon.appendChild(svg("circle", { cx: 8, cy: 8, r: 2.1 }));
    if (masked) icon.appendChild(svg("path", { d: "M2.5 2.5l11 11" }));
    button.appendChild(icon);
    return button;
  }

  function renderMaskButton() {
    Array.prototype.forEach.call(document.querySelectorAll(".mask-toggle"), drawMaskButton);
  }

  // An eye button for beside a screenshot button; screenshots leave it out.
  function maskButton() {
    return drawMaskButton(el("button", { type: "button", class: "btn btn-ghost btn-icon mask-toggle no-snapshot", onclick: toggleMask }));
  }

  function toggleMask() {
    var detailFocus = document.activeElement === $("chart-detail-head").querySelector(".mask-toggle");
    masked = !masked;
    try { localStorage.setItem(MASK_STORE, masked ? "1" : "0"); } catch (err) {}
    document.documentElement.classList.toggle("mask-accounts", masked);
    renderMaskButton();
    if (!status) return;
    renderStatus();
    if (history) renderChart();
    if (detailFocus) {
      var eye = $("chart-detail-head").querySelector(".mask-toggle");
      if (eye) eye.focus({ preventScroll: true });
    }
  }

  // ---- Screenshots ----

  // The camera buttons copy a PNG of an account card, of all cards or of
  // the detail chart to the clipboard, as the page shows it, masking
  // included. The nodes are cloned without the .no-snapshot buttons and
  // drawn with the page's style sheet through an SVG foreignObject on a
  // canvas, at the screen's pixel ratio. Animations, transitions and hover
  // styles are left out. Nothing outside the page is loaded, so the canvas
  // stays readable.
  function canCopyImage() {
    return !!(window.ClipboardItem && navigator.clipboard && navigator.clipboard.write && window.isSecureContext);
  }

  // A PNG blob of the nodes side by side in a frame width pixels wide. The
  // frame's style (.snapshot-frame in page.css) is part of the page's style
  // sheet, so the frame is measured off screen with the same style the
  // image is drawn with.
  function snapshotPng(nodes, width) {
    var body = getComputedStyle(document.body);
    var frame = el("div", { class: "snapshot-frame" });
    frame.style.width = width + "px";
    frame.style.fontFamily = body.fontFamily;
    frame.style.fontSize = body.fontSize;
    frame.style.lineHeight = body.lineHeight;
    nodes.forEach(function (node) {
      var copy = node.cloneNode(true);
      Array.prototype.forEach.call(copy.querySelectorAll(".no-snapshot, .tooltip, [visibility='visible'][pointer-events='none']"), function (n) {
        n.parentNode.removeChild(n);
      });
      frame.appendChild(copy);
    });
    // Measured off screen, with the page's layout.
    var host = el("div", { class: "snapshot-host", "aria-hidden": "true" }, [frame]);
    document.body.appendChild(host);
    var w = Math.ceil(frame.getBoundingClientRect().width), h = Math.ceil(frame.getBoundingClientRect().height);
    document.body.removeChild(host);
    var scale = Math.max(1, Math.min(3, window.devicePixelRatio || 1));
    var css = Array.prototype.map.call(document.querySelectorAll("style"), function (s) { return s.textContent; }).join("\n");
    var root = document.documentElement, theme = root.getAttribute("data-theme");
    var markup = "<svg xmlns=\"http://www.w3.org/2000/svg\" width=\"" + w * scale + "\" height=\"" + h * scale + "\" viewBox=\"0 0 " + w + " " + h + "\"" +
      (theme ? " data-theme=\"" + theme + "\"" : "") +
      " class=\"" + root.className + "\" lang=\"" + root.lang + "\">" +
      "<style><![CDATA[" + css.split("]]>").join("]]]]><![CDATA[>") + "]]></style>" +
      "<foreignObject x=\"0\" y=\"0\" width=\"" + w + "\" height=\"" + h + "\">" + new XMLSerializer().serializeToString(frame) + "</foreignObject></svg>";
    return new Promise(function (resolve, reject) {
      var img = new Image();
      img.onload = function () {
        var canvas = document.createElement("canvas");
        canvas.width = w * scale;
        canvas.height = h * scale;
        try {
          canvas.getContext("2d").drawImage(img, 0, 0, canvas.width, canvas.height);
          canvas.toBlob(function (blob) { if (blob) resolve(blob); else reject(new Error("canvas")); }, "image/png");
        } catch (err) { reject(err); }
      };
      img.onerror = function () { reject(new Error("image")); };
      img.src = "data:image/svg+xml;charset=utf-8," + encodeURIComponent(markup);
    });
  }

  // Writes the PNG to the clipboard within the click, which the browser
  // requires, while the image is still being drawn.
  function copySnapshot(nodes) {
    var width = nodes.reduce(function (max, n) { return Math.max(max, n.getBoundingClientRect().width); }, 0);
    var png;
    try { png = snapshotPng(nodes, Math.ceil(width) + 24); } catch (err) { png = Promise.reject(err); }
    var write;
    try { write = navigator.clipboard.write([new ClipboardItem({ "image/png": png })]); } catch (err) { write = Promise.reject(err); }
    png.catch(function () {});
    write.then(function () { toast(translate("snapshot_copied")); }, function (err) {
      toast(translate("snapshot_failed", (err && (err.message || err.name)) || String(err)));
    });
  }

  // The button for all cards, beside "Refresh all".
  function renderCardsSnapshot() {
    var old = $("snapshot-cards"), button = snapshotButton("snapshot_cards", function () { return [$("accounts")]; });
    button.id = "snapshot-cards";
    if (old) old.parentNode.replaceChild(button, old);
    else $("refresh-all").parentNode.insertBefore(button, $("refresh-all"));
    if (!$("mask-cards")) {
      var eye = maskButton();
      eye.id = "mask-cards";
      button.parentNode.insertBefore(eye, button);
    }
  }

  // A camera button that copies a screenshot of the nodes nodesOf returns.
  function snapshotButton(label, nodesOf) {
    var ok = canCopyImage();
    var icon = svg("svg", { viewBox: "0 0 16 16", width: 15, height: 15, "aria-hidden": "true" });
    icon.appendChild(svg("path", { d: "M2 5.5A1.5 1.5 0 0 1 3.5 4h1.6l1.1-1.5h3.6L10.9 4h1.6A1.5 1.5 0 0 1 14 5.5v6a1.5 1.5 0 0 1-1.5 1.5h-9A1.5 1.5 0 0 1 2 11.5z" }));
    icon.appendChild(svg("circle", { cx: 8, cy: 8.5, r: 2.4 }));
    var text = ok ? translate(label) : translate("snapshot_unsupported");
    return el("button", { type: "button", class: "btn btn-ghost btn-icon snapshot no-snapshot", title: text, "aria-label": text, disabled: !ok,
      onclick: function () { copySnapshot(nodesOf()); } }, [icon]);
  }

  // ---- Status rendering ----

  function renderHeader() {
    var state = $("state");
    clear(state);
    if (!status.enabled) state.appendChild(badge("muted", translate("state_disabled")));
    else if (!status.running) state.appendChild(badge("warning", translate("state_starting")));
    else state.appendChild(badge("success", translate("state_running")));
    var parts = [];
    var last = parseTime(status.last_poll), next = parseTime(status.next_poll);
    if (last) parts.push(translate("last_poll", fmtClock(last), fmtAgo(last)));
    // Without new statuses the next query is not known to come.
    if (next && statusFailures < STATUS_FAILURES_STALE) parts.push(translate("next_poll", fmtClock(next), fmtIn(next)));
    var meta = $("meta");
    clear(meta);
    meta.appendChild(document.createTextNode("v" + status.version));
    if (status.latest_version && status.release_url) meta.appendChild(updateLink());
    if (parts.length) meta.appendChild(document.createTextNode(" · " + parts.join(" · ")));
  }

  // A green ring with a green up arrow after the version, linking to the newer
  // release.
  function updateLink() {
    var hint = translate("update_hint", status.latest_version);
    var icon = svg("svg", { viewBox: "0 0 16 16", width: 14, height: 14, "aria-hidden": "true" });
    icon.appendChild(svg("circle", { cx: 8, cy: 8, r: 7.25 }));
    icon.appendChild(svg("path", { d: "M8 11.5V4.5M5 7.5l3-3 3 3" }));
    var link = el("a", { class: "update", href: status.release_url, target: "_blank", rel: "noopener", title: hint, "aria-label": hint });
    link.appendChild(icon);
    return link;
  }

  function notice(text) {
    return el("div", { class: "notice" }, [el("span", { class: "notice-icon", text: "!" }), el("span", {}, maskedNodes(text))]);
  }

  function renderNotices() {
    var box = $("notices");
    clear(box);
    if (status.config_error) box.appendChild(notice(translate("config_error", status.config_error)));
    if (status.lock_error) box.appendChild(notice(status.lock_error));
    if (status.list_error) box.appendChild(notice(status.list_error));
    if (status.models_error) box.appendChild(notice(translate("models_error", status.models_error)));
    if (status.notify_error) box.appendChild(notice(translate("notify_error", status.notify_error)));
    if (status.mcp && status.mcp.enabled && !status.mcp.running && status.mcp.error) box.appendChild(notice(translate("mcp_error", status.mcp.error)));
    // No channel is how notifications are turned off, so it is a hint in the
    // settings rather than a notice.
    $("notify-off").hidden = !(status.config && !status.config.bark_url && !(status.config.webhook && status.config.webhook.url));
    if (status.config && status.config.ignition && status.config.ignition.enabled && !status.config.models_api_key) {
      box.appendChild(notice(translate("no_models_key")));
    }
  }

  // An empty window shows no fill: its whole track turns dark red and
  // striped instead.
  function quotaRow(group, w, index, account) {
    var remaining = Math.max(0, Math.min(100, w.remaining));
    var level = quotaLevel(w.remaining);
    var reset = parseTime(w.reset);
    var meta = [el("span", { class: "quota-percent" + (level === "empty" ? " percent-empty" : ""), text: Math.round(remaining) + "%" })];
    if (reset) {
      var left = reset.getTime() - Date.now();
      meta.push(el("span", { class: "quota-reset", text: fmtDateTimeDay(reset) }));
      meta.push(el("span", { class: "quota-countdown" + (left > 0 && left <= 3600000 ? " soon" : ""), text: fmtCountdown(left) }));
    }
    return el("div", { class: "quota-row" }, [
      el("div", { class: "quota-row-head" }, [
        el("span", { class: "quota-name", text: windowName(w) }),
        el("span", { class: "quota-meta" }, meta)
      ]),
      el("div", { class: "quota-bar" + (level === "empty" ? " bar-empty" : ""), role: "meter", "aria-valuemin": "0", "aria-valuemax": "100",
        "aria-valuenow": String(Math.round(remaining)), "aria-label": translate("remaining_aria", masked ? accountAlias(account) : group.label, windowName(w)) }, [
        level === "empty" ? null : el("span", { class: "quota-fill fill-" + level, style: "width:" + remaining + "%;--meter-index:" + index })
      ])
    ]);
  }

  // The foot of a group gives the source and the time of its latest reading.
  function freshness(group) {
    var latest = null, pick = null;
    (group.windows || []).forEach(function (w) {
      var t = parseTime(w.observed_at);
      if (t && (!latest || t > latest)) { latest = t; pick = w; }
    });
    if (!pick) return null;
    var source = pick.source === "passive" ? "passive" : "active";
    return el("div", { class: "group-foot" }, [
      el("span", { class: "source source-" + source, text: translate("source_" + source) }),
      el("span", { title: fmtDateTime(latest), text: translate("updated", fmtAgo(latest)) })
    ]);
  }

  // ---- Account order ----

  // Cards follow account_order, a list of credential file names, the key
  // account_weights uses too. The status API already returns the accounts
  // in this order; the page sorts them again by the config it last read, so
  // a new order shows at once instead of after the plugin applies it.
  // Accounts not in the list keep their order from the API, after the
  // listed ones. pendingOrder is an order being saved; it stays in place
  // over configs read before that save finishes.
  var pendingOrder = null;

  function sortAccounts() {
    if (!status || !status.accounts) return;
    var order = Array.isArray(rawConfig.account_order) ? rawConfig.account_order : [];
    var pos = {};
    order.forEach(function (name, i) { if (!Object.prototype.hasOwnProperty.call(pos, name)) pos[name] = i; });
    var rank = function (a) { return Object.prototype.hasOwnProperty.call(pos, a.name) ? pos[a.name] : order.length; };
    status.accounts = status.accounts.map(function (a, i) { return { a: a, i: i }; }).sort(function (x, y) {
      return (rank(x.a) - rank(y.a)) || (x.i - y.i);
    }).map(function (x) { return x.a; });
  }

  // Saves the full list of credential file names in their new order through
  // the save queue. Cards and chart show it at once.
  function saveAccountOrder(names) {
    var say = claimState($("account-order-state"));
    pendingOrder = names.slice();
    rawConfig.account_order = names.slice();
    sortAccounts();
    renderAccounts();
    if (history) renderChart();
    saveQueue = saveQueue.then(function () {
      return patchConfig({ account_order: names }).then(function (token) {
        showApplied(say, token);
        if (pendingOrder && pendingOrder.join("\n") === names.join("\n")) pendingOrder = null;
        return rereadConfig();
      }, function (err) {
        if (pendingOrder && pendingOrder.join("\n") === names.join("\n")) pendingOrder = null;
        say("failed", err.message);
        if (err.message !== "unauthorized") toast(translate("order_failed", err.message));
        return loadConfig().catch(function () {}).then(function () {
          sortAccounts();
          renderAccounts();
          if (history) renderChart();
        });
      });
    });
  }

  function reducedMotion() { return window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches; }

  function accountRows() { return Array.prototype.slice.call($("account-rows").children); }

  // FLIP begins at each row's current painted position, even if its previous
  // move is unfinished. Drop targets use offsetTop instead, without transforms.
  function animateAccountRows(change) {
    var rows = accountRows(), before = rows.map(function (row) { return row.getBoundingClientRect().top; });
    rows.forEach(function (row) { if (row.orderAnimation) row.orderAnimation.cancel(); });
    change();
    rows.forEach(function (row, i) {
      if (row.classList.contains("account-placeholder")) return;
      var dy = before[i] - row.getBoundingClientRect().top;
      if (dy && row.animate && !reducedMotion()) {
        row.orderAnimation = row.animate([{ transform: "translateY(" + dy + "px)" }, { transform: "none" }],
          { duration: 180, easing: getComputedStyle(row).getPropertyValue("--ease-out-strong").trim() });
      }
    });
  }

  // The original row is a placeholder; an inert fixed copy follows the
  // pointer. Status refreshes wait through both dragging and settling.
  var accountDrag = null;
  var accountsBehind = false;

  function startAccountDrag(e, row, handle) {
    if (e.button !== 0 || e.isPrimary === false || accountDrag) return;
    e.preventDefault();
    var active = document.activeElement;
    if (active && active.closest("#account-rows") && active.tagName === "INPUT") active.blur();
    if (row.orderAnimation) row.orderAnimation.cancel();
    var rect = row.getBoundingClientRect(), copy = row.cloneNode(true);
    copy.classList.add("account-floating");
    copy.setAttribute("aria-hidden", "true");
    copy.setAttribute("inert", "");
    copy.style.width = rect.width + "px";
    copy.style.height = rect.height + "px";
    copy.style.left = rect.left + "px";
    copy.style.top = rect.top + "px";
    $("settings").appendChild(copy);
    accountDrag = { row: row, copy: copy, handle: handle, pointer: e.pointerId,
      before: accountRows(), top: rect.top, grab: e.clientY - rect.top, y: e.clientY, settling: false };
    row.classList.add("account-placeholder");
    $("account-rows").classList.add("sorting");
    handle.setPointerCapture(e.pointerId);
    document.addEventListener("pointermove", moveAccountDrag);
    document.addEventListener("pointerup", endAccountDrag);
    document.addEventListener("pointercancel", endAccountDrag);
    document.addEventListener("keydown", cancelAccountDrag);
    window.addEventListener("scroll", scrollAccountDrag, true);
  }

  // The index is determined by the other rows' layout midpoints. Animated
  // transforms never feed back into hit testing, so a stationary pointer
  // cannot make rows oscillate between positions.
  function accountDropIndex(rows, y, top) {
    var index = 0;
    rows.forEach(function (row) { if (y > top + row.offsetTop + row.offsetHeight / 2) index++; });
    return index;
  }

  function moveAccountDrag(e) {
    var drag = accountDrag;
    if (!drag || drag.settling || e.pointerId !== drag.pointer) return;
    drag.y = e.clientY;
    drag.copy.style.transform = "translateY(" + (e.clientY - drag.grab - drag.top) + "px)";
    var box = $("account-rows"), rows = accountRows().filter(function (row) { return row !== drag.row; });
    var index = accountDropIndex(rows, e.clientY, box.getBoundingClientRect().top);
    var next = rows[index] || null;
    if (drag.row.nextElementSibling !== next) animateAccountRows(function () { box.insertBefore(drag.row, next); });
  }

  function scrollAccountDrag() {
    if (accountDrag) moveAccountDrag({ pointerId: accountDrag.pointer, clientY: accountDrag.y });
  }

  function cancelAccountDrag(e) {
    if (e.key !== "Escape" || !accountDrag) return;
    e.preventDefault();
    endAccountDrag({ pointerId: accountDrag.pointer, type: "pointercancel" });
  }

  function endAccountDrag(e) {
    var drag = accountDrag;
    if (!drag || drag.settling || e.pointerId !== drag.pointer) return;
    drag.settling = true;
    document.removeEventListener("pointermove", moveAccountDrag);
    document.removeEventListener("pointerup", endAccountDrag);
    document.removeEventListener("pointercancel", endAccountDrag);
    document.removeEventListener("keydown", cancelAccountDrag);
    window.removeEventListener("scroll", scrollAccountDrag, true);
    if (drag.handle.hasPointerCapture(drag.pointer)) drag.handle.releasePointerCapture(drag.pointer);
    var cancelled = e.type === "pointercancel", box = $("account-rows");
    if (cancelled) animateAccountRows(function () { drag.before.forEach(function (row) { box.appendChild(row); }); });
    var rect = drag.row.getBoundingClientRect(), from = drag.copy.getBoundingClientRect();
    var finish = function () {
      drag.copy.remove();
      drag.row.classList.remove("account-placeholder");
      box.classList.remove("sorting");
      var names = accountRows().map(function (row) { return row.getAttribute("data-account"); });
      var before = drag.before.map(function (row) { return row.getAttribute("data-account"); });
      accountDrag = null;
      if (!cancelled && names.join("\n") !== before.join("\n")) saveAccountOrder(names);
      else if (accountsBehind) renderAccounts();
      else renderAccountSettings();
    };
    if (drag.copy.animate && !reducedMotion()) {
      var animation = drag.copy.animate([
        { transform: "translateY(" + (from.top - drag.top) + "px)" },
        { transform: "translate(" + (rect.left - from.left) + "px," + (rect.top - drag.top) + "px)" }
      ], { duration: 180, easing: getComputedStyle(drag.copy).getPropertyValue("--ease-out-strong").trim(), fill: "forwards" });
      animation.finished.then(finish, finish);
    } else finish();
  }

  function makeAccountSetting(account) {
    var row = el("div", { class: "account-setting", "data-account": account.name });
    var handle = el("span", { class: "drag-handle", "aria-hidden": "true" });
    handle.addEventListener("pointerdown", function (e) { startAccountDrag(e, row, handle); });
    row.appendChild(handle);
    row.appendChild(el("span", { class: "type-badge" }));
    row.appendChild(el("div", { class: "account-identity" }, [
      el("span", { class: "strong " + SENSITIVE }), el("span", { class: "account-email " + SENSITIVE })
    ]));
    ["name", "weight"].forEach(function (kind) {
      var input = el("input", { type: kind === "weight" ? "number" : "text", class: SENSITIVE,
        "data-account-field": kind, autocomplete: "off", spellcheck: "false" });
      if (kind === "weight") { input.step = "any"; input.min = "0"; }
      input.addEventListener("change", function () { saveAccountField(input, row); });
      row.appendChild(el("label", {}, [el("span", { class: "field-label" }, [
        el("span", { text: translate(kind === "name" ? "rename" : "weight") })
      ]), input]));
    });
    return row;
  }

  function renderAccountSettings() {
    if (accountDrag) { accountsBehind = true; return; }
    var box = $("account-rows"), counts = {}, existing = new Map();
    var active = box.contains(document.activeElement) ? document.activeElement : null;
    var selection = active && active.type === "text" ? [active.selectionStart, active.selectionEnd] : null;
    status.accounts.forEach(function (a) { counts[a.provider] = (counts[a.provider] || 0) + 1; });
    accountRows().forEach(function (row) { existing.set(row.getAttribute("data-account"), row); });
    status.accounts.forEach(function (account, index) {
      var row = existing.get(account.name) || makeAccountSetting(account);
      existing.delete(account.name);
      row.account = account;
      // Avoid moving unchanged nodes: reparenting a focused input blurs it.
      if (box.children[index] !== row) box.insertBefore(row, box.children[index] || null);
      var spoken = masked ? accountAlias(index) : account.email || account.name;
      var badge = row.querySelector(".type-badge");
      badge.className = "type-badge type-" + account.provider;
      badge.textContent = providerTitle(account.provider);
      var identity = row.querySelector(".account-identity");
      identity.firstChild.textContent = account.title;
      identity.lastChild.textContent = account.email || account.name;
      [identity.firstChild, identity.lastChild].forEach(function (node) {
        if (masked) node.removeAttribute("title"); else node.title = node.textContent;
      });
      row.querySelector(".drag-handle").title = translate("drag_handle");
      Array.prototype.forEach.call(row.querySelectorAll("[data-account-field]"), function (input) {
        var kind = input.getAttribute("data-account-field"), weight = kind === "weight";
        input.parentNode.firstChild.firstChild.textContent = translate(weight ? "weight" : "rename");
        input.setAttribute("aria-label", translate(weight ? "account_weight_aria" : "account_name_aria", spoken));
        input.parentNode.classList.toggle("account-weight-empty", weight && counts[account.provider] <= 1);
        input.disabled = weight && counts[account.provider] <= 1;
        saveEntry(saveHost(input), input);
        var saved = rawConfig.account_weights && Number(rawConfig.account_weights[account.name]);
        var value = weight ? (saved > 0 ? fmtWeight(saved) : "") : (account.note || "").split(/\r?\n/)[0].trim();
        if (!input.accountDirty && !input.accountPending && document.activeElement !== input) {
          input.value = value;
          input.accountSaved = value;
        }
        if (weight) input.placeholder = translate("weight_default", fmtWeight(Number(account.default_weight) > 0 ? Number(account.default_weight) : 1));
      });
    });
    existing.forEach(function (row) { row.remove(); });
    if (active && active.isConnected && document.activeElement !== active) {
      active.focus({ preventScroll: true });
      if (selection) active.setSelectionRange(selection[0], selection[1]);
    }
  }

  function renderAccounts() {
    // Rebuilding the cards would drop the one being dragged.
    if (accountDrag) { accountsBehind = true; return; }
    accountsBehind = false;
    renderAccountSettings();
    var box = $("accounts");
    clear(box);
    if (!status.accounts.length) {
      var titles = providerList().map(function (p) { return p.title; });
      box.appendChild(el("p", { class: "empty", text: status.running ? translate("no_accounts", listText(titles)) : translate("first_query") }));
      return;
    }
    var meterIndex = 0;
    // Weights only matter for a total, so they show on services with
    // several accounts.
    var counts = {};
    status.accounts.forEach(function (a) { counts[a.provider] = (counts[a.provider] || 0) + 1; });
    var hidden = hiddenGroups();
    status.accounts.forEach(function (account, index) {
      // A group without windows is a retired pool the plugin keeps so old
      // readings cannot bring it back; it has nothing to show.
      var live = (account.groups || []).filter(function (g) { return (g.windows || []).length; });
      var groups = live.filter(function (g) { return !groupHidden(hidden, account.provider, g.source_label); });
      // An account whose quota groups are all hidden shows no card.
      if (!groups.length && live.length) return;
      var card = el("div", { class: "card account", "data-account": account.name });
      var pooledAccount = counts[account.provider] > 1, weight = accountWeight(account);
      var action = "refresh:" + account.auth_index, refreshState = actions[action] || (actions[action] = {});
      var refresh = el("button", { type: "button", class: "btn btn-ghost btn-sm no-snapshot", text: translate("refresh"),
        disabled: !!refreshState.busy, onclick: function () {
          runAction(refresh, API + "/refresh", { auth_index: account.auth_index }, translate("refreshed", account.title), action);
        } });
      refreshState.button = refresh;
      card.appendChild(el("div", { class: "account-head" }, [
        el("span", { class: "type-badge type-" + account.provider }, [
          el("span", { class: "type-badge-label", title: masked ? null : account.title }, maskedNodes(account.title)),
          pooledAccount && weight !== 1 ? el("span", { class: "account-weight", title: translate("weight"), text: "×" + fmtWeight(weight) }) : null
        ]),
        el("span", { class: "account-email " + SENSITIVE, title: masked ? null : account.email || account.name, text: account.email || account.name }),
        account.plan ? el("span", { class: "account-plan", title: account.plan, text: account.plan }) : null
      ]));
      var footer = el("div", { class: "account-footer" });
      groups.forEach(function (group, i) {
        var block = el("div", { class: "quota-group" });
        if (group.source_label && group.source_label !== providerTitle(account.provider)) {
          block.appendChild(el("div", { class: "group-title", text: group.source_label }));
        }
        (group.windows || []).forEach(function (w) { block.appendChild(quotaRow(group, w, meterIndex++, index)); });
        var foot = freshness(group);
        if (foot) (i === groups.length - 1 ? footer : block).appendChild(foot);
        card.appendChild(block);
      });
      var cooldown = parseTime(account.cooldown_until);
      if (cooldown && account.stale_cooldown) {
        card.appendChild(el("div", { class: "error-text", text: translate("cooldown_stale", fmtDateTime(cooldown)) }));
      } else if (cooldown) {
        card.appendChild(el("div", { class: "cell-note", text: translate("cooldown", fmtDateTime(cooldown), fmtIn(cooldown)) }));
      }
      var suspension = suspensionNote(account);
      if (suspension) {
        card.appendChild(el("div", { class: "quota-group" }, [
          el("div", {}, [badge("failure", translate("suspended"))]),
          el("div", { class: "cell-note", text: suspension })
        ]));
      }
      footer.appendChild(el("div", { class: "account-tools no-snapshot" }, [
        refresh, snapshotButton("snapshot_card", function () { return [card]; })
      ]));
      card.appendChild(footer);
      if (account.error) card.appendChild(el("div", { class: "error-text" }, maskedNodes(account.error)));
      box.appendChild(card);
    });
  }

  // How the suspended mark of an Antigravity account ends, "" while it does
  // not hold automatic ignition. A mark only quota queries found ends with a
  // successful one; one an ignition found or confirmed needs an ignition,
  // whose button shows only for the targets of the ignition table.
  function suspensionNote(account) {
    if (account.provider !== "antigravity" || account.credential_problem !== "suspended" || !account.credential_blocked) return "";
    if (!account.credential_ignited) return translate("suspended_note_query");
    var ignition = (status.config && status.config.ignition) || {};
    var button = ignition.enabled && (status.targets || []).some(function (t) { return t.auth_index === account.auth_index; });
    return translate(button ? "suspended_note" : "suspended_note_setup");
  }

  // suspension is the suspensionNote of the target's account. The mark stops
  // automatic ignition of all its targets, whatever else holds one back.
  function targetStatus(t, suspension) {
    var tr = translate;
    if (suspension) return { kind: "failure", text: tr("suspended"), title: (t.circuit_reason ? t.circuit_reason + " · " : "") + suspension };
    if (t.blocked_window) {
      var until = parseTime(t.blocked_until);
      var blocked = t.blocked_window === "5h" || t.blocked_window === "7d" ? tr("blocked_" + t.blocked_window) : tr("blocked_other", t.blocked_window);
      return { kind: "muted", text: blocked, title: until ? tr("blocked_until", fmtDateTime(until)) : tr("blocked_wait") };
    }
    var circuit = parseTime(t.circuit_until);
    if (circuit) return { kind: "failure", text: tr("paused_until", fmtDateTime(circuit)), title: t.circuit_reason };
    if (t.consecutive_failures > 0) return { kind: "warning", text: tr("failures", t.consecutive_failures), title: t.last_error };
    if (t.rolling) return { kind: "muted", text: tr("rolling") };
    return { kind: "success", text: tr("normal") };
  }

  // The hours of the daily ignition slots (ignite.Schedule.SlotHours): every
  // 5 hours from start_hour, the last one not after end_hour, which is on
  // the next day when it is not after start_hour. A slot at the next
  // start_hour belongs to the next day. The hours are clock hours: on a day
  // daylight saving time skips one of them, the engine has no slot at that
  // hour (ignite.Schedule.daySlots), and the note still lists it.
  function ignitionSlots(ignition) {
    var start = ignition.start_hour || 0, end = ignition.end_hour || 0, out = [];
    if (end <= start) end += 24;
    for (var hour = start; hour <= end && hour < start + 24; hour += 5) out.push(hour % 24);
    return out;
  }

  // An hour of the ignition hours as the form has it: an integer of the
  // field, kept in 0-23 like config.Parse does, else fallback, the hour in
  // effect.
  function slotHour(input, fallback) {
    var value = input && String(input.value).trim() !== "" ? Number(input.value) : NaN;
    if (!Number.isInteger(value)) value = Math.floor(Number(fallback)) || 0;
    return Math.min(23, Math.max(0, value));
  }

  // "Ignition times: 07:00 · 12:00 · 17:00 · 22:00 (Asia/Singapore)": the
  // slots of ignition (ignitionSlots), in the time zone set, else the
  // offset of the CPA server, as "UTC+8".
  function ignitionSlotsText(ignition, st) {
    var times = ignitionSlots(ignition).map(function (hour) { return pad(hour) + ":00"; }).join(" · ");
    return translate("ignition_slots", times, zoneSet(st) ? st.timezone : "UTC" + utcOffset(Number(st && st.utc_offset_seconds) || 0));
  }

  // The ignition times under the hours of the settings, following the
  // fields as they are typed.
  function renderIgnitionSlots() {
    var form = $("settings").elements, ignition = (status && status.config && status.config.ignition) || {};
    $("ignition-slots").textContent = ignitionSlotsText({
      start_hour: slotHour(form["ignition.start_hour"], ignition.start_hour),
      end_hour: slotHour(form["ignition.end_hour"], ignition.end_hour)
    }, status);
  }

  // Compare wall dates so a daylight saving change cannot move tomorrow.
  function targetTime(label, value, today) {
    var t = parseTime(value), text = "—";
    if (t) {
      var day = Math.floor(shifted(t).getTime() / 86400000);
      var date = day === today ? translate("today") : day === today + 1 ? translate("tomorrow") : fmtDay(t);
      text = date + " " + fmtClock(t);
    }
    return el("td", { class: "target-time mono", "data-label": translate(label), title: fmtDateTimeDay(t), text: text });
  }

  function renderTargets() {
    var body = $("targets");
    clear(body);
    var ignition = (status.config && status.config.ignition) || {};
    $("ignition-card").hidden = !ignition.enabled;
    if (!ignition.enabled) return;
    $("target-slots").textContent = ignitionSlotsText(ignition, status);
    $("ignition-note").textContent = translate("ignition_note", ignition.grace_seconds);
    if (!status.targets.length) {
      body.appendChild(el("tr", {}, [el("td", { colspan: "7", class: "empty", text: translate("no_targets") })]));
      return;
    }
    var today = Math.floor(shifted(new Date()).getTime() / 86400000);
    var suspensions = Object.create(null);
    (status.accounts || []).forEach(function (a) { suspensions[a.auth_index] = suspensionNote(a); });
    status.targets.forEach(function (t) {
      var st = targetStatus(t, suspensions[t.auth_index]), title = groupTitle(t.key, t.label);
      var action = "ignite:" + t.key, state = actions[action] || (actions[action] = {});
      var button = el("button", { type: "button", class: "btn btn-secondary btn-sm", text: translate("ignite_now"), disabled: !!state.busy, onclick: function () {
        if (!confirm(translate("ignite_confirm", title))) return;
        runAction(button, API + "/ignite", { target: t.key }, translate("ignited", title), action);
      } });
      state.button = button;
      var statusCell = el("td", { class: "target-status" }, [badge(st.kind, st.text)]);
      if (st.title) statusCell.appendChild(el("div", { class: "cell-note" }, maskedNodes(st.title)));
      body.appendChild(el("tr", {}, [
        el("td", { class: "target-name strong" }, maskedNodes(title)),
        targetTime("col_next", t.next_due, today),
        targetTime("col_reset", t.reset, today),
        targetTime("col_last", t.last_success, today),
        el("td", { class: "target-model mono", text: t.last_model || "—" }),
        statusCell,
        el("td", { class: "actions" }, [button])
      ]));
    });
  }

  function outsideLink(text, url) {
    return el("a", { class: "event-link", href: url, target: "_blank", rel: "noopener noreferrer", text: text });
  }

  // ---- 第三方重置信号 ----

  var resetFeeds = [
    { source: "codex", product: "Codex", site: "Did Codex Reset", pages: [] },
    { source: "agy", product: "Antigravity", site: "Agy Reset", pages: [] }
  ];
  var resetFilter = "all", resetLimit = 5, resetOpen = new Set(), resetDrawn = "";

  // 上游新增记录时页码会移动。先按站内信号 ID 去重，再合并同一排期的不同帖子。
  // 各站点独立处理，时间和范围恰好相同的两个服务不能合并。
  function resetRows(feed, now, pages) {
    var signals = new Map(), events = new Map();
    (pages || feed.pages).forEach(function (page) {
      page.items.forEach(function (r) {
        var prev = signals.get(r.id);
        if (!prev || (r.version || 1) > (prev.version || 1)) signals.set(r.id, r);
      });
    });
    signals.forEach(function (r) {
      var key = r.schedule || "id:" + r.id, prev = events.get(key);
      if (prev && +parseTime(prev.announced) >= +parseTime(r.announced)) return;
      events.set(key, r);
    });
    var rows = [];
    events.forEach(function (r, key) {
      var start = parseTime(r.start), end = parseTime(r.end) || start, state = r.state;
      // 窗口结束不是完成信号。等待站点确认期间不显示“已重置”。
      if (state === "pending" && end && +end <= now) state = "elapsed";
      rows.push({ item: r, key: feed.source + "/" + key, site: feed.site, product: feed.product,
        state: state, pending: state === "pending", at: +(start || parseTime(r.announced)) });
    });
    return rows;
  }

  function resetOrder(a, b) {
    if (a.pending !== b.pending) return a.pending ? -1 : 1;
    return a.pending ? (a.at || Infinity) - (b.at || Infinity) : b.at - a.at;
  }

  function resetStamp(t, now) {
    if (!t) return "—";
    var year = shifted(t).getUTCFullYear();
    return (year === shifted(new Date(now)).getUTCFullYear() ? "" : year + "/") + fmtDateTime(t);
  }

  function resetTime(row, now) {
    var r = row.item, start = parseTime(r.start), end = parseTime(r.end), announced = parseTime(r.announced);
    var label = resetStamp(start, now), until = start, hint = "reset_due";
    if (!start) label = announced ? translate("reset_posted", resetStamp(announced, now)) : "—";
    if (r.deadline && end) {
      label = translate("reset_by", resetStamp(end, now));
      until = end;
    } else if (start && end > start) {
      label += " ～ " + resetStamp(end, now);
      hint = now < +start ? "reset_opens" : "reset_closes";
      until = now < +start ? start : end;
    }
    var left = row.pending && until && +until > now ? +until - now : 0;
    return { label: label, note: left ? translate(hint, left < 60000 ? "<1m" : fmtCountdown(left)) : "" };
  }

  function appendReset(body, row, now) {
    var r = row.item, timing = resetTime(row, now), expanded = resetOpen.has(row.key);
    var style = row.pending ? "warning" : row.state === "completed" ? "success" : "muted";
    var label = "reset_" + row.state + "_state";
    if (r.banked && row.pending) label = "reset_credit_due";
    if (r.banked && row.state === "completed") label = "reset_credited";
    var links = el("div", { class: "reset-links" });
    var url = localized(r.details);
    if (r.announced) links.appendChild(el("span", { text: translate("reset_posted", resetStamp(parseTime(r.announced), now)) }));
    links.appendChild(url ? outsideLink(row.site, url) : el("span", { text: row.site }));
    if (r.post) links.appendChild(outsideLink(translate("reset_post"), r.post));
    var detail = el("tr", { class: "reset-detail", hidden: !expanded }, [el("td", { colspan: "6" }, [
      links, r.text ? el("div", { class: "reset-original", text: r.text }) : null
    ])]);
    var action = el("button", { type: "button", class: "btn btn-sm btn-ghost", "aria-expanded": String(expanded),
      text: translate(expanded ? "collapse" : "reset_details"), onclick: function () {
        detail.hidden = !detail.hidden;
        if (detail.hidden) resetOpen.delete(row.key); else resetOpen.add(row.key);
        action.setAttribute("aria-expanded", String(!detail.hidden));
        action.textContent = translate(detail.hidden ? "reset_details" : "collapse");
      } });
    body.appendChild(el("tr", { class: "reset-row" }, [
      el("td", { class: "reset-when" }, [timing.label, el("div", { class: "reset-countdown", text: timing.note })]),
      el("td", { class: "reset-state" }, [badge(style, translate(label))]),
      el("td", { class: "reset-service", text: row.product }),
      el("td", { class: "reset-scope", text: localized(r.scope) }),
      el("td", { class: "reset-confidence num" }, [el("span", { text: translate("reset_confidence") + " " }), pct(r.confidence == null ? null : r.confidence * 100)]),
      el("td", { class: "actions" }, [action])
    ]));
    body.appendChild(detail);
  }

  function loadResetPage(feed, page) {
    feed.loading = true;
    feed.failed = false;
    return api("GET", API + "/resets?source=" + feed.source + "&page=" + page, undefined, 30000).then(function (data) {
      if (!Array.isArray(data.items) || typeof data.more !== "boolean") throw new Error(translate("bad_response"));
      if (page === 1) {
        feed.due = Date.now() + (data.fresh_for || 300) * 1000;
        delete data.fresh_for;
        // 页码可能已移动。重读时单独保留上次展开的记录，不把两次读取混排。
        if (JSON.stringify(feed.pages[0]) !== JSON.stringify(data)) {
          if (!feed.previous && feed.pages.length > 1) feed.previous = feed.pages;
          feed.pages = [];
        }
      }
      feed.pages[page - 1] = data;
    }).catch(function () {
      feed.failed = true;
      feed.retry = Date.now() + 300000;
    }).then(function () {
      feed.loading = false;
      updateResets();
    });
  }

  // 每个来源先取一页。上游将待重置排期放在最前，它们不占历史条数。
  function nextResetPage(feed, entries, limit, now) {
    if (!feed.pages.length || now >= feed.due) return 1;
    var last = feed.pages[feed.pages.length - 1];
    if (last.more && entries.filter(function (row) { return !row.pending; }).length < limit) return feed.pages.length + 1;
    return 0;
  }

  function resetMessage(failed, loading, empty) {
    var message = $("reset-message");
    // 两个站点独立刷新。保留各自的“重试”按钮，避免另一站点的进度变化移走焦点。
    if (message.resetLang !== lang) {
      message.resetLang = lang;
      clear(message);
      resetFeeds.forEach(function (feed) {
        feed.alert = el("div", { class: "error-text" }, [translate("reset_error", feed.site),
          el("button", { class: "btn btn-ghost btn-sm", type: "button", text: translate("retry"), onclick: function () {
            feed.failed = false;
            updateResets();
          } })]);
        message.appendChild(feed.alert);
      });
      message.progress = el("div");
      message.appendChild(message.progress);
    }
    resetFeeds.forEach(function (feed) { feed.alert.hidden = !failed.includes(feed); });
    var text = loading ? translate("loading") : empty && !failed.length ? translate("reset_none") : "";
    message.progress.className = empty ? "empty" : "hint";
    message.progress.hidden = !text;
    if (message.progress.textContent !== text) message.progress.textContent = text;
  }

  // 切换筛选时，尚未返回的请求只更新自己的来源。
  function updateResets() {
    if (!contentReady || $("view-quota").hidden || document.hidden || keyAsked()) return;
    var now = Date.now(), rows = [], more = false, loading = false, failed = [];
    resetFeeds.forEach(function (feed) {
      if (resetFilter !== "all" && feed.source !== resetFilter) return;
      var entries = resetRows(feed, now), last = feed.pages[feed.pages.length - 1];
      var need = nextResetPage(feed, entries, resetLimit, now);
      if (need && !feed.loading && (!feed.failed || now >= feed.retry)) loadResetPage(feed, need);
      if (!need) feed.previous = null;
      rows = rows.concat(feed.previous ? resetRows(feed, now, feed.previous) : entries);
      if (feed.failed && need) failed.push(feed);
      else if (last && last.more) more = true;
      if (feed.loading) loading = true;
    });
    rows.sort(resetOrder);
    var limit = rows.filter(function (r) { return r.pending; }).length + resetLimit;
    $("reset-more").hidden = rows.length <= limit && !more;
    $("reset-more").setAttribute("aria-disabled", String(loading));
    $("reset-collapse").hidden = resetLimit === 5;
    resetMessage(failed, loading, !rows.length);
    var visible = rows.slice(0, limit), body = $("reset-rows");
    $("reset-table").hidden = !visible.length;
    // 状态轮询只更新倒计时，避免打断阅读、选取原文和键盘操作。
    var stamp = JSON.stringify([lang, zoneKey(status), shifted(new Date(now)).getUTCFullYear(), visible]);
    if (stamp === resetDrawn) {
      body.querySelectorAll(".reset-countdown").forEach(function (node, i) {
        if (visible[i].pending) node.textContent = resetTime(visible[i], now).note;
      });
      return;
    }
    resetDrawn = stamp;
    clear(body);
    visible.forEach(function (row) { appendReset(body, row, now); });
  }

  // ---- Events ----

  // Badge style per event type; the label is ev_<kind> in the dictionary.
  var EVENT_TYPES = {
    ignite: "success", ignite_manual: "success", ignite_failed: "warning", ignite_paused: "failure", model_refused: "warning",
    cooldown_stale: "warning", plan_change: "warning", notify: "muted", notify_failed: "warning", codex_reset: "muted", agy_reset: "muted", error: "failure",
    reset: "success", exhausted: "warning", credential_invalid: "failure", credential_restored: "success"
  };
  var EVENTS_COLLAPSED = 12, EVENTS_MAX = 100;
  var eventsExpanded = false;
  // Resets of 5-hour windows, one per service every five hours, show only
  // when chosen; the choice is kept in this browser.
  var EVENTS_STORE = "lamplighter-events-5h";
  var showFiveHourResets = false;
  try { showFiveHourResets = localStorage.getItem(EVENTS_STORE) === "1"; } catch (err) {}

  // The events a notification reports, by its notify_kind. A notification
  // sent within NOTIFY_LAG of such an event of the same quota group shows
  // as a mark on that event's row instead of a row of its own.
  var NOTIFY_TRIGGERS = {
    recovery: ["reset"], circuit: ["ignite_paused"], cooldown: ["cooldown_stale"], plan: ["plan_change"],
    credential: ["credential_invalid"], suspended: ["credential_invalid"], rate_limited: ["credential_invalid"],
    credential_ok: ["credential_restored"], codex_reset: ["codex_reset"], agy_reset: ["agy_reset"]
  };
  // The sites whose reset signals are forwarded, by the kind of their events
  // and notifications, which concern no account.
  var RESET_SITES = { codex_reset: "Did Codex Reset", agy_reset: "Agy Reset" };
  // How long, in seconds, a notification may follow its event, as [from,
  // to]. Notifications that failed are retried with later polls for up to
  // an hour, so most kinds allow 70 minutes. Reset signals record their
  // event after sending, so their notifications come a little before it.
  var NOTIFY_LAG = {
    recovery: [0, 4200], circuit: [0, 4200], cooldown: [0, 4200], plan: [0, 4200], credential: [0, 4200],
    suspended: [0, 4200], rate_limited: [0, 4200], credential_ok: [0, 4200], codex_reset: [-300, 300],
    agy_reset: [-300, 300]
  };
  // An ignition pause this many seconds from a credential problem of the
  // same quota group is part of it and shares its row.
  var PAUSE_PAIR = 60;
  // Error texts longer than this are cut in the list; the tooltip keeps all.
  var ERROR_CHARS = 160;

  function groupLabel(key) {
    var label = "";
    ((status && status.accounts) || []).forEach(function (a) {
      (a.groups || []).forEach(function (g) { if (g.key === key) label = g.label; });
    });
    return label;
  }

  // The quota groups of the accounts with more than one, by group key, with
  // the provider of the account. Their labels, such as "Claude / GPT" of an
  // Antigravity account, name models rather than the service, so the chart,
  // its table, the ignition table and the events name the service too. A
  // card shows the groups under the service badge and needs no such name.
  function sharedGroups(accounts) {
    var out = {};
    (accounts || []).forEach(function (a) {
      if ((a.groups || []).length > 1) a.groups.forEach(function (g) { out[g.key] = a.provider; });
    });
    return out;
  }

  // The quota groups that hidden_groups of the applied config hides, as a
  // set of "<provider>|<source label>". The cards and the chart leave them
  // out; the plugin still queries and records them.
  function hiddenGroups() {
    var out = {}, list = status && status.config && status.config.hidden_groups;
    (Array.isArray(list) ? list : []).forEach(function (id) { if (typeof id === "string") out[id] = true; });
    return out;
  }

  // list, a saved hidden_groups, as config.Parse reads it: its strings
  // trimmed of the white space strings.TrimSpace trims (PUBLIC_URL_TRIM),
  // without empty ones and duplicates. A list written by hand may differ
  // from the applied one the checkboxes show.
  function hiddenList(list) {
    var out = [];
    (Array.isArray(list) ? list : []).forEach(function (id) {
      if (typeof id !== "string") return;
      id = id.replace(PUBLIC_URL_TRIM, "");
      if (id && out.indexOf(id) < 0) out.push(id);
    });
    return out;
  }

  function groupHidden(hidden, provider, sourceLabel) {
    return !!sourceLabel && hidden[provider + "|" + sourceLabel] === true;
  }

  // "Antigravity · " before the label of a group of sharedGroups.
  function servicePrefix(provider) {
    var title = provider ? providerTitle(provider) : "";
    return title ? title + " · " : "";
  }

  // A short form of the service, for chart rows too narrow for its title:
  // "AG" for Antigravity, the initials of a title of several words, else
  // its first two letters.
  var SERVICE_SHORT = { antigravity: "AG" };
  function serviceShort(provider) {
    if (SERVICE_SHORT[provider]) return SERVICE_SHORT[provider];
    var title = provider ? providerTitle(provider) : "";
    if (title.length <= 3) return title;
    var words = title.split(/[\s-]+/).filter(Boolean);
    return (words.length > 1 ? words.map(function (w) { return w[0]; }).join("") : title.slice(0, 2)).toUpperCase();
  }

  function shortPrefix(provider) {
    var short = provider ? serviceShort(provider) : "";
    return short ? short + " · " : "";
  }

  // The title of a quota group label as it shows apart from its account
  // card, for provider as sharedGroups gives it (none for an account with
  // one group): name, the service in front (prefix) and its short form for
  // a narrow chart (short). A label that already names the service, such
  // as "Claude" of the main group of a Claude account or "Antigravity#main"
  // of a credential event, stays as it is. The chart's rows, its totals,
  // its table, the ignition table and the events all take their titles
  // here.
  function groupName(provider, label) {
    var title = provider && label ? providerTitle(provider) : "";
    if (!title || label === title || label.indexOf(title + "#") === 0) return { name: label, prefix: "", short: "" };
    var prefix = servicePrefix(provider);
    return { name: prefix + label, prefix: prefix, short: shortPrefix(provider) };
  }

  // The title of the label of quota group key.
  function groupTitle(key, label) {
    return groupName(sharedGroups(status && status.accounts)[key], label).name;
  }

  // Events of an account rather than one of its quota groups: credential
  // problems, their end, and their notifications. Their group key is the
  // account's first quota group only so that the event finds its account.
  var ACCOUNT_EVENTS = { credential_invalid: true, credential_restored: true };
  var ACCOUNT_NOTIFY_KINDS = { credential: true, suspended: true, rate_limited: true, credential_ok: true };

  // The label of an event in the list and the chart's tooltips: a quota
  // group's label with its service as groupTitle gives it, an account's as
  // it is.
  function eventTitle(ev, label) {
    if (ACCOUNT_EVENTS[ev.kind]) return label;
    if ((ev.kind === "notify" || ev.kind === "notify_failed") && ACCOUNT_NOTIFY_KINDS[notifyKind(ev)]) return label;
    return groupTitle(ev.group, label);
  }

  function retryText(seconds) {
    return seconds < 60 ? translate("ev_seconds", seconds) : translate("ev_minutes", Math.round(seconds / 60));
  }

  function cutText(text, max) {
    var chars = Array.from(text);
    return chars.length > max ? chars.slice(0, max - 1).join("").replace(/\s+$/, "") + "…" : text;
  }

  // One line for an error text, which can hold a JSON body from the
  // provider over many lines: the text before the body, then the status
  // code, reason and message from it. Without a JSON body, the first line.
  function errorSummary(text) {
    text = String(text == null ? "" : text).trim();
    var start = text.indexOf("{"), end = text.lastIndexOf("}"), body = null;
    if (start >= 0 && end > start) {
      try { body = JSON.parse(text.slice(start, end + 1)); } catch (err) { body = null; }
    }
    if (!body || typeof body !== "object") {
      var first = text.split(/\r?\n/).filter(function (line) { return line.trim(); })[0] || "";
      return cutText(first.trim(), ERROR_CHARS);
    }
    var e = body.error && typeof body.error === "object" ? body.error : body;
    var code = null, reason = "", message = "";
    [e.code, e.status, body.status, body.code].forEach(function (v) {
      if (code == null && (typeof v === "number" || /^\d{3}$/.test(String(v)))) code = String(v);
    });
    var http = text.slice(end + 1).match(/HTTP (\d{3})/) || text.slice(0, start).match(/HTTP (\d{3})/);
    if (code == null && http) code = http[1];
    (Array.isArray(e.details) ? e.details : []).forEach(function (d) {
      if (!reason && d && typeof d.reason === "string") reason = d.reason;
    });
    [e.status, e.type, e.code, typeof body.error === "string" ? body.error : null].forEach(function (v) {
      if (!reason && typeof v === "string" && v && !/^\d+$/.test(v)) reason = v;
    });
    [e.message, body.message, body.error_description, e.error_description].forEach(function (v) {
      if (!message && typeof v === "string" && v.trim()) message = v.trim().split(/\r?\n/)[0];
    });
    var parts = [code != null ? "HTTP " + code : "", reason, message].filter(function (s) { return s; });
    var prefix = text.slice(0, start).trim();
    var line = parts.join(" · ");
    if (prefix) line = prefix + (/[：:]$/.test(prefix) ? (/：$/.test(prefix) ? "" : " ") : " ") + line;
    return cutText(line || text.split(/\r?\n/)[0].trim(), ERROR_CHARS);
  }

  // What a notification reports. Notifications recorded before notify_kind
  // existed are told by their title, in either language; see
  // internal/notify/text.go.
  function notifyKind(ev) {
    var p = ev.params || {};
    if (p.notify_kind) return p.notify_kind;
    var title = String(p.title || ev.detail || ev.message || "").replace(/^推送失败 /, "");
    var starts = function (prefix) { return title.indexOf(prefix) === 0; };
    if (/^(📅|✅) Codex /.test(title)) return "codex_reset";
    if (starts("✅")) return "recovery";
    if (title.indexOf("点火已暂停") >= 0 || title.indexOf("ignition paused") >= 0) return "circuit";
    if (starts("🎫")) return "plan";
    if (title.indexOf("CPA 仍在冷却") >= 0 || title.indexOf("CPA still cooling down") >= 0) return "cooldown";
    if (starts("🟡") || starts("🟠") || starts("🔴")) return "quota";
    if (starts("⏰")) return "reminder";
    return "";
  }

  // The kind ("5h", "7d" or "") and short label of the window of a reset or
  // exhausted event. Events recorded without them have only the window ID.
  function eventWindow(p) {
    var id = String(p.window || "");
    if (p.label) return { kind: p.kind || "", label: p.label };
    var kind = id === "five-hour" || /-5h$/.test(id) ? "5h" : id === "seven-day" || id.indexOf("weekly") >= 0 ? "7d" : "";
    return { kind: kind, label: kind || id };
  }

  // Whether two events concern the same quota group. Notifications and some
  // events were recorded without the group and only have its label.
  function sameSubject(a, b) {
    if (a.group && b.group) return a.group === b.group;
    return !!a.label && a.label === b.label;
  }

  function eventSeconds(ev) { var t = parseTime(ev.time); return t ? t.getTime() / 1000 : 0; }

  // The rows of the event list, newest first like events: a notification
  // that reports an event joins that event's row (pushes); one that reports
  // none, such as a quota alert, stays a row of its own. A recovery joins
  // the reset of each window it names, or without window names the latest
  // reset and those of the same poll. Other notifications join their latest
  // event. Resets of 5-hour windows are left out unless chosen, together
  // with their notifications; hidden counts them.
  function eventRows(events, showFiveHour) {
    var rows = events.map(function (ev) { return { event: ev, t: eventSeconds(ev), pushes: [] }; });
    // A credential problem found by ignition also pauses it: the pause
    // joins the problem's row (paused), and so do its notifications.
    rows.forEach(function (row) {
      if (row.event.kind !== "ignite_paused") return;
      var host = rows.filter(function (other) {
        return other.event.kind === "credential_invalid" && !other.paused && Math.abs(other.t - row.t) <= PAUSE_PAIR && sameSubject(row.event, other.event);
      }).sort(function (a, b) { return Math.abs(a.t - row.t) - Math.abs(b.t - row.t); })[0];
      if (!host) return;
      host.paused = row.event;
      row.host = host;
    });
    rows.forEach(function (row) {
      var ev = row.event;
      if (ev.kind !== "notify" && ev.kind !== "notify_failed") return;
      row.notifyKind = notifyKind(ev);
      var triggers = NOTIFY_TRIGGERS[row.notifyKind];
      if (!triggers) return;
      var p = ev.params || {};
      var windows = row.notifyKind === "recovery" && p.windows ? p.windows.split(",").map(function (w) { return w.trim(); }) : null;
      var lag = NOTIFY_LAG[row.notifyKind];
      // Reset signals concern no account: their events and notifications
      // have no quota group.
      var global = !!RESET_SITES[row.notifyKind];
      var hits = rows.filter(function (other) {
        var o = other.event, dt = row.t - other.t;
        if (triggers.indexOf(o.kind) < 0 || dt < lag[0] || dt > lag[1]) return false;
        if (global ? ev.group || o.group : !sameSubject(ev, o)) return false;
        return !windows || windows.indexOf((o.params || {}).window) >= 0;
      }).sort(function (a, b) { return Math.abs(row.t - a.t) - Math.abs(row.t - b.t); })
        .map(function (h) { return h.host || h; });
      if (!hits.length) return;
      var chosen;
      if (windows) {
        var seen = {};
        chosen = hits.filter(function (h) {
          var w = (h.event.params || {}).window;
          if (seen[w]) return false;
          seen[w] = true;
          return true;
        });
      } else if (row.notifyKind === "recovery") {
        chosen = hits.filter(function (h) { return Math.abs(hits[0].t - h.t) <= 60; });
      } else chosen = [hits[0]];
      chosen.forEach(function (h) { h.pushes.push(ev); });
      row.merged = true;
    });
    var hidden = 0, fiveHour = 0;
    var out = rows.filter(function (row) {
      if (row.merged || row.host) return false;
      var ev = row.event;
      if (ev.kind === "reset" && eventWindow(ev.params || {}).kind === "5h") {
        fiveHour++;
        if (!showFiveHour) { hidden++; return false; }
      }
      return true;
    });
    return { rows: out, hidden: hidden, fiveHour: fiveHour };
  }

  // A notification title without the label the label column shows, such as
  // "🟡 GPT · 5h 45%" under the label GPT.
  function notifyTitle(title, label) {
    title = String(title || "");
    var at = label ? title.indexOf(label + " · ") : -1;
    return at >= 0 && at <= 3 ? title.slice(0, at) + title.slice(at + label.length + 3) : title;
  }

  // How an event shows in the list, in the page language: the badge style
  // and text, the label, a one-line detail, the full text for the tooltip
  // (tip), an appeal link, and the texts of the detail that are sensitive
  // as a whole (secrets): error texts from the provider, which may name an
  // account. whole marks a detail that is sensitive as a whole: the detail
  // of an error event, and of an older event without a label, whose message
  // may name an account that no longer exists. Events written before params
  // existed keep their stored Chinese text.
  function eventView(ev, notifyKindOf, paused) {
    var p = ev.params || {};
    var known = EVENT_TYPES[ev.kind];
    var view = {
      style: known || (ev.level === "error" ? "failure" : ev.level === "warn" ? "warning" : "muted"),
      badge: known ? translate("ev_" + ev.kind) : ev.kind,
      label: ev.label || (ev.group ? groupLabel(ev.group) : ""),
      detail: "", tip: "", secrets: [], whole: false, link: ""
    };
    // Masked, these details hide whole: errors, and older events without
    // params that stored no label or whose text is a failure or warning,
    // as their text may name accounts since removed or renamed. The label
    // looked up from the current quota group does not count: it may differ
    // from the name in the text.
    view.whole = ev.kind === "error" || (!ev.params && (!ev.label || view.style === "failure" || view.style === "warning"));
    var time = function (value) { return fmtDateTime(parseTime(value)); };
    var error = function (summary, full) {
      var line = summary || errorSummary(full);
      view.secrets.push(line, String(full || ""));
      return line;
    };
    if (!ev.params) {
      var detail = ev.detail || ev.message || "";
      if (!ev.detail && view.label && detail.indexOf(view.label + " ") === 0) detail = detail.slice(view.label.length + 1);
      if (!ev.detail) detail = detail.replace(/^点火成功（(.+?)），下次重置 /, "$1 · 下次重置 ");
      view.detail = errorSummary(detail);
      view.tip = detail;
      return view;
    }
    switch (ev.kind) {
      case "ignite": case "ignite_manual":
        view.detail = p.reset ? translate("ev_ignited", p.model, time(p.reset)) : p.model || "";
        break;
      case "ignite_failed":
        // A manual ignition is not retried.
        if (p.manual === "1") {
          view.detail = error(p.summary, p.error);
          view.tip = p.error || view.detail;
          break;
        }
        // A retry after the tolerance of the slot waits for the next slot
        // (retry_at); retry_unknown, when the schedule finds no slot.
        var retryAt = parseTime(p.retry_at);
        var retryKey = p.retry_unknown === "1" ? "ev_retry_unknown" : retryAt ? "ev_retry_slot" : p.cooldown ? "ev_retry_cooldown" : "ev_retry";
        var retryWhen = retryAt ? time(p.retry_at) : retryText(Number(p.retry_seconds) || 0);
        view.detail = translate(retryKey, retryWhen, error(p.summary, p.error));
        view.tip = translate(retryKey, retryWhen, p.error || "");
        break;
      case "ignite_paused":
        // A pause for an invalid credential or a suspended account has no
        // end; it lasts until the credential changes.
        var pausedKey = parseTime(p.until) ? "ev_paused" : p.reason === "auth" || p.reason === "suspended" ? "ev_paused_" + p.reason : "";
        var pausedLine = error(p.summary, p.error);
        view.detail = !pausedKey ? pausedLine : pausedKey === "ev_paused" ? translate(pausedKey, time(p.until), pausedLine) : translate(pausedKey, pausedLine);
        view.tip = !pausedKey ? p.error || pausedLine : pausedKey === "ev_paused" ? translate(pausedKey, time(p.until), p.error || "") : translate(pausedKey, p.error || "");
        break;
      case "model_refused":
        view.detail = translate("ev_refused", p.model, p.fallback, p.hours);
        break;
      case "notify": case "notify_failed":
        var kind = notifyKindOf || notifyKind(ev);
        if (ev.kind === "notify" && (kind === "quota" || kind === "reminder")) view.badge = translate("ev_notify_" + kind);
        if (!view.label && RESET_SITES[kind]) view.label = RESET_SITES[kind];
        var title = notifyTitle(p.title, view.label);
        if (ev.kind === "notify") view.detail = title;
        else {
          view.detail = translate("ev_notify_failed_detail", title, error("", p.error));
          view.tip = translate("ev_notify_failed_detail", p.title || "", p.error || "");
        }
        break;
      case "cooldown_stale":
        view.detail = translate("ev_cooldown", time(p.until));
        break;
      case "plan_change":
        view.detail = p.from + " → " + p.to;
        break;
      case "codex_reset": case "agy_reset":
        view.detail = translate("ev_codex_sent", p.count);
        break;
      case "reset": case "exhausted":
        var win = eventWindow(p), left = pct(Number(p.remaining)), at = parseTime(p.reset);
        view.detail = !at ? translate("ev_window_left", win.label, left)
          : translate(ev.kind === "reset" ? "ev_window_next" : "ev_window_due", win.label, left, fmtDateTime(at));
        break;
      case "credential_invalid":
        if (p.reason === "suspended" || p.reason === "rate_limited") view.badge = translate("ev_credential_" + p.reason);
        var codes = [p.status ? "HTTP " + p.status : "", p.code].filter(Boolean).join(" · ");
        var line = error(p.summary, p.error || codes);
        // A problem found by ignition, or with its pause in the row, says
        // that ignition is paused, until when for a rate limit.
        var stops = paused || p.source === "ignite";
        var until = parseTime(p.until) || parseTime(paused && (paused.params || {}).until);
        if (stops) view.detail = until ? translate("ev_ignite_paused_until", line, fmtDateTime(until)) : translate("ev_ignite_paused_note", line);
        else view.detail = p.reason === "rate_limited" && until ? translate("ev_limited_until", line, fmtDateTime(until)) : line;
        // The tooltip adds the full error of the pause in the row.
        view.tip = [[codes, p.summary].filter(Boolean).join(" · ") || line, p.appeal_url || "", paused && (paused.params || {}).error || ""]
          .filter(Boolean).join("\n");
        if (/^https?:\/\//i.test(p.appeal_url || "")) view.link = p.appeal_url;
        break;
      case "credential_restored":
        view.detail = p.source === "ignite" || p.source === "query" ? translate("ev_source_" + p.source) : "";
        break;
      case "error":
        view.detail = errorSummary(ev.detail || ev.message || "");
        view.tip = ev.detail || ev.message || "";
        break;
      default:
        view.detail = ev.detail || ev.message || "";
    }
    return view;
  }

  // The label and detail of an event, for the chart's tooltips.
  function eventParts(ev) {
    var view = eventView(ev);
    return { label: eventTitle(ev, view.label) || "—", detail: view.detail };
  }

  // The label and detail of an event as nodes, with the account names
  // marked SENSITIVE by what the fields mean: the label names the quota
  // group of an account, so it is sensitive as a whole, and so is its text
  // within the detail, such as in a notification title, and an error text
  // from the provider.
  function eventMasked(ev, view) {
    view = view || eventView(ev);
    var label = view.label ? [el("span", { class: SENSITIVE, text: eventTitle(ev, view.label) })] : [document.createTextNode("—")];
    var detail = view.whole ? [el("span", { class: SENSITIVE, text: view.detail })] : maskedNodes(view.detail, [view.label].concat(view.secrets));
    return { label: label, detail: detail };
  }

  // A mark after the detail for the notifications of an event: sent, or
  // failed with the errors in its tooltip.
  function pushMarks(pushes) {
    var marks = [];
    var sent = pushes.filter(function (ev) { return ev.kind === "notify"; });
    var failed = pushes.filter(function (ev) { return ev.kind === "notify_failed"; });
    if (sent.length) {
      marks.push(el("span", { class: "event-mark", title: masked ? null : sent.map(function (ev) { return (ev.params || {}).title || ev.detail || ""; }).join("\n"),
        text: translate("ev_notify") }));
    }
    if (failed.length) {
      marks.push(el("span", { class: "event-mark failed", title: masked ? null : failed.map(function (ev) {
        var p = ev.params || {};
        return p.title ? translate("ev_notify_failed_detail", p.title, p.error || "") : ev.detail || ev.message || "";
      }).join("\n"), text: translate("ev_notify_failed") }));
    }
    return marks;
  }

  function renderEvents() {
    var list = $("events");
    clear(list);
    var more = $("events-more");
    var filter = $("events-5h"), filterText = $("events-5h-label");
    var built = eventRows(status.events || [], showFiveHourResets);
    if (filter) {
      filter.checked = showFiveHourResets;
      filterText.textContent = translate(built.fiveHour ? "ev_show_5h_count" : "ev_show_5h", built.fiveHour);
    }
    if (!built.rows.length) {
      list.appendChild(el("p", { class: "empty", text: translate("no_events") }));
      more.hidden = true;
      return;
    }
    var total = Math.min(built.rows.length, EVENTS_MAX), previousDay;
    // Headings follow filtering and limiting, so they never count as events.
    built.rows.slice(0, eventsExpanded ? EVENTS_MAX : EVENTS_COLLAPSED).forEach(function (row) {
      var ev = row.event, view = eventView(ev, row.notifyKind, row.paused), nodes = eventMasked(ev, view);
      var cell = [el("span", { class: "event-text", title: masked ? null : view.tip || view.detail || null }, nodes.detail)];
      if (view.link) cell.push(outsideLink(translate("ev_appeal"), view.link));
      var stamp = fmtDateTime(parseTime(ev.time)), parts = stamp.split(" "), day = parts[0];
      if (day !== previousDay) {
        list.appendChild(el("div", { class: "event-day", role: "row" }, [
          el("span", { role: "rowheader", "aria-colspan": "4", text: day })
        ]));
        previousDay = day;
      }
      list.appendChild(el("div", { class: "event-row", role: "row" }, [
        el("span", { class: "event-time", role: "cell", text: parts[1] || "—", title: stamp }),
        el("span", { class: "event-type", role: "cell" }, [badge(view.style, view.badge)]),
        el("span", { class: "event-label", role: "cell" }, nodes.label),
        el("span", { class: "event-detail", role: "cell" }, cell.concat(pushMarks(row.pushes)))
      ]));
    });
    more.hidden = total <= EVENTS_COLLAPSED;
    more.textContent = eventsExpanded ? translate("collapse") : translate("show_more", total);
  }

  // The provider settings, built when the provider list changes: a monitor
  // switch per provider under Services, with the quota groups to show (see
  // renderShownGroups), and a row per provider in the ignition table. Providers that cannot be ignited show no ignition switch
  // or model; those with quota groups to choose get a row of group
  // checkboxes.
  function renderServiceRows() {
    var body = $("ignition-rows"), monitors = $("monitor-rows");
    var list = providerList();
    var ids = list.map(function (p) { return p.id; }).join(",");
    if (body.getAttribute("data-ids") === ids) return false;
    clear(body);
    clear(monitors);
    list.forEach(function (p) {
      monitors.appendChild(el("div", { class: "service-monitor" }, [
        el("label", { class: "inline" }, [
          el("input", { name: "providers." + p.id + ".monitor", type: "checkbox", "data-service": p.id, "data-label": "monitor_service" }),
          el("span", { text: p.title })
        ]),
        el("div", { class: "shown-groups", "data-shown-groups": p.id, hidden: true }, [
          el("span", { class: "field-label", "data-i18n": "shown_groups", text: translate("shown_groups") }),
          el("div", { class: "checks" })
        ])
      ]));
      var cells = [el("td", { class: "strong", text: p.title })];
      if (p.ignite) {
        cells.push(el("td", {}, [el("input", { name: "providers." + p.id + ".ignite", type: "checkbox", "data-service": p.id, "data-label": "ignite_service" })]));
        cells.push(el("td", {}, [el("input", { name: "providers." + p.id + ".model", type: "text", "data-service": p.id })]));
      } else {
        cells.push(el("td", { class: "muted", text: "—" }));
        cells.push(el("td", { class: "muted", "data-i18n": "no_ignition", text: translate("no_ignition") }));
      }
      body.appendChild(el("tr", {}, cells));
      if (p.groups && p.groups.length) {
        body.appendChild(el("tr", { class: "sub-row" }, [el("td"), el("td", { colspan: "2" }, [
          el("span", { class: "field-label", "data-groups-label": p.id }),
          el("div", { class: "checks", "data-groups": p.id }),
          el("span", { class: "hint", "data-groups-hint": p.id })
        ])]));
      }
    });
    body.setAttribute("data-ids", ids);
    return true;
  }

  // Labels of the service rows in the current language. The model inputs
  // show, after the automatic rule, the model the next ignition starts with.
  function renderServiceText() {
    var next = status.next_models || {};
    var form = $("settings");
    providerList().forEach(function (p) {
      Array.prototype.forEach.call(form.querySelectorAll("[data-service='" + p.id + "'][data-label]"), function (input) {
        input.setAttribute("aria-label", translate(input.getAttribute("data-label"), p.title));
      });
      var model = form.elements["providers." + p.id + ".model"];
      if (model) {
        var text = translate("model_auto", localized(p.model_hint));
        if (next[p.id]) text += " - " + next[p.id];
        model.setAttribute("placeholder", text);
      }
      var label = form.querySelector("[data-groups-label='" + p.id + "']");
      if (label) label.textContent = translate("ignite_groups", p.title);
      var hint = form.querySelector("[data-groups-hint='" + p.id + "']");
      if (hint) hint.textContent = localized(p.groups_hint);
    });
  }

  // The time zone the page shows times in. A change redraws the chart and
  // the times in the settings from the data the page has.
  function zoneKey(st) {
    return st.timezone + "|" + st.utc_offset_seconds;
  }

  var shownZone = null;
  function renderZoneChange() {
    var zone = zoneKey(status), changed = shownZone !== null && zone !== shownZone;
    shownZone = zone;
    if (!changed) return;
    $("timezone-note").textContent = timezoneText();
    renderIgnitionSlots();
    if (!history) return;
    if (chartPointer || chartCard.contains(document.activeElement)) chartBehind = true;
    else renderChart();
  }

  // A change of hidden_groups redraws the chart from the loaded history;
  // the cards are drawn with every status anyway.
  var shownHidden = null;
  function renderHiddenChange() {
    var key = Object.keys(hiddenGroups()).sort().join("\n"), changed = shownHidden !== null && key !== shownHidden;
    shownHidden = key;
    if (!changed || !history) return;
    if (chartPointer || chartCard.contains(document.activeElement)) chartBehind = true;
    else renderChart();
  }

  function renderStatus() {
    if (!contentReady) return;
    sortAccounts();
    checkApplied();
    renderHeader();
    renderNotices();
    // Rows built after the first fill need their values.
    if (renderServiceRows() && settingsFilled) fillSettings({ providers: true, hidden_groups: true });
    // Accounts can report quota groups the checkboxes do not list yet.
    if (settingsFilled) renderAllShownGroups(effectiveConfig(), document.activeElement);
    renderServiceText();
    // Before the first load starts, start() loads the chosen window. A
    // change of the quota groups (see noteGroups) drops the cached
    // histories, and the chart is loaded again.
    var dropped = noteGroups();
    if ((renderWindowButtons() || dropped) && (history || historyLoading)) loadHistory(dropped);
    renderAccounts();
    renderTargets();
    updateResets();
    renderEvents();
    renderLanguageNote();
    renderHiddenChange();
    renderMcp();
    renderZoneChange();
    renderStale();
  }

  function fetchStatus(timeout, signal) {
    return api("GET", API + "/status", undefined, timeout, signal).then(function (data) {
      if (Array.isArray(data)) throw new Error(translate("bad_response"));
      return data;
    });
  }

  // Whether data is a status as recent as the one shown, by the time the
  // plugin made it (now). Requests for the status run side by side, such
  // as the periodic refresh, the poll after a save and an action, and an
  // answer can arrive after that of a later request, seconds older. A
  // status older by 5 minutes or more is taken: the plugin's clock was set
  // back.
  function statusNewer(data) {
    var made = data && parseTime(data.now), shown = status && parseTime(status.now);
    if (!made || !shown) return true;
    var behind = shown.getTime() - made.getTime();
    return behind <= 0 || behind >= 300000;
  }

  // Takes a status, unless it is older than the one shown; returns whether
  // it took it. A status taken, from any answer, ends the connection
  // notice (statusFailures).
  function useStatus(data) {
    if (!statusNewer(data)) return false;
    statusFailures = 0;
    status = data;
    renderStatus();
    reportLanguage();
    return true;
  }

  // Status refreshes that failed in a row, as while CPA restarts. From
  // STATUS_FAILURES_STALE on, a notice at the top says since when the data
  // stands, with a button to load the page again; the page does not reload
  // on its own, which could repeat without end.
  var statusFailures = 0;
  var STATUS_FAILURES_STALE = 2;

  // Reads the status. A failure counts in statusFailures, unless it is one
  // of the poll after a save (poll), which gives up after POLL_TIMEOUT: a
  // plugin slow to answer is no broken connection. Any status read ends
  // the count.
  function loadStatus(timeout, poll) {
    return fetchStatus(timeout).then(function (data) {
      statusFailures = 0;
      useStatus(data);
      renderStale();
    }, function (err) {
      // A 401 asks for the key instead.
      if (!poll && err.message !== "unauthorized") statusFailures++;
      // The relative times of the header move on.
      if (contentReady && status) { renderHeader(); renderStale(); }
      throw err;
    });
  }

  function renderStale() {
    var box = $("stale-notice");
    clear(box);
    box.hidden = !status || statusFailures < STATUS_FAILURES_STALE;
    if (box.hidden) return;
    var made = parseTime(status.now);
    box.appendChild(el("span", { class: "notice-icon", text: "!" }));
    box.appendChild(el("span", { class: "notice-text", text: translate("stale_notice", made ? fmtClock(made) : "—") }));
    box.appendChild(el("button", { type: "button", class: "btn btn-secondary btn-sm", text: translate("reload"), onclick: function () { location.reload(); } }));
  }

  // action names the state of the button in actions, for a button that
  // each status draws anew: a button drawn while the request is under way
  // is disabled too.
  function runAction(button, path, body, success, action) {
    var state = action ? actions[action] || (actions[action] = {}) : null;
    var busy = function (on) {
      button.disabled = on;
      if (!state) return;
      state.busy = on;
      if (state.button) state.button.disabled = on;
    };
    busy(true);
    return api("POST", path, body).then(function (data) {
      if (data.status) useStatus(data.status);
      toast(data.ok ? success : translate("failed", data.error));
      loadHistory(true);
    }).catch(function (err) {
      if (err.message !== "unauthorized") toast(translate("failed", err.message));
    }).then(function () { busy(false); });
  }

  // The account name is the first line of the CPA credential note. Renaming
  // replaces that line and keeps the rest of the note. CPA trims the note, so
  // a note whose first line is empty takes its name from the next line;
  // clearing the name of a note with more lines therefore deletes the note,
  // after a confirmation. The account is then refreshed so that the plugin
  // reads the new note at once. The quota query of the refresh can fail for
  // reasons unrelated to the name, which the plugin applies anyway, so its
  // result only updates the page.
  function saveAccountName(account, note) {
    return api("PATCH", "/v0/management/auth-files/fields", { name: account.name, note: note }).then(function () {
      // A new list, so that the name is masked at once (accountSecrets).
      status.accounts = (status.accounts || []).map(function (a) {
        if (a.name === account.name) a.note = note;
        return a;
      });
      return api("POST", API + "/refresh", { auth_index: account.auth_index }).then(function (data) {
        if (data.status) useStatus(data.status);
      }, function () { /* the name shows after the next poll */ }).then(function () { loadHistory(true); });
    });
  }

  function fmtWeight(weight) { return String(Math.round(weight * 100) / 100); }

  function accountNote(note, name) {
    var rest = (note || "").split(/\r?\n/).slice(1).join("\n").trim();
    return name ? (name + "\n" + rest).trim() : "";
  }

  function accountFieldHost(input) { return saveHost(input); }

  // Account fields have no config input name: names go to CPA credentials,
  // and weights patch a shared map built from the preceding queued save.
  // Dirty or pending fields survive polling, sorting and earlier saves.
  // Each field owns its result; the heading summarizes failures and progress.
  function saveAccountField(input, row) {
    var host = accountFieldHost(input), binding = saveEntry(host, input);
    var account = row.account, kind = input.getAttribute("data-account-field"), weight = kind === "weight";
    var answer = weight ? input.value.trim() : input.value.replace(/\s+/g, " ").trim();
    var value = Number(answer), gen = input.accountEdit || 0;
    if (weight && (input.validity.badInput || (answer !== "" && (!isFinite(value) || value <= 0)))) {
      setSaveState(host, "failed", translate("weight_invalid"), input);
      return;
    }
    if (answer === input.accountSaved && !input.accountPending && !input.hasAttribute("aria-invalid")) {
      input.value = answer;
      input.accountDirty = false;
      return;
    }
    if (!weight && !answer && (account.note || "").split(/\r?\n/).slice(1).join("\n").trim() && !confirm(translate("rename_clear_note"))) {
      input.value = input.accountSaved;
      input.accountDirty = false;
      return;
    }
    var note = !weight ? accountNote(account.note, answer) : "";
    var say = claimState(host, input);
    input.accountPending = (input.accountPending || 0) + 1;
    saveQueue = saveQueue.then(function () {
      if (!weight) return saveAccountName(account, note).then(function () { say("saved", translate("save_saved")); });
      var latest = rawConfig.account_weights;
      var weights = latest && typeof latest === "object" ? JSON.parse(JSON.stringify(latest)) : {};
      if (answer === "") delete weights[account.name]; else weights[account.name] = value;
      return patchConfig({ account_weights: Object.keys(weights).length ? weights : null }).then(function (token) {
        showApplied(say, token);
        return rereadConfig();
      });
    }).then(function () {
      input = binding.input;
      if ((input.accountEdit || 0) === gen) {
        input.value = weight && answer !== "" ? fmtWeight(value) : answer;
        input.accountSaved = input.value;
        input.accountDirty = false;
      }
    }).catch(function (err) {
      input = binding.input;
      if ((input.accountEdit || 0) === gen) input.accountDirty = true;
      say("failed", err.message);
    }).then(function () {
      input = binding.input;
      input.accountPending--;
      renderAccounts();
      if (history) renderChart();
    });
  }

  // ---- Chart ----

  // Time ranges follow the quota window, in hours for the 5-hour quota and
  // days for the 7-day quota: one unit; half of a window plus one (3h, 4d);
  // a window plus one (6h, 8d); half a day or month, which fits two whole
  // windows (12h, 15d); a day or a month; five windows plus one (26h, 36d).
  // Keys are the history endpoint's range values.
  // Each entry is the range value, the count and the unit of its label.
  var RANGES = {
    "5h": [["1h", 1, "h"], ["3h", 3, "h"], ["6h", 6, "h"], ["12h", 12, "h"], ["24h", 24, "h"], ["26h", 26, "h"]],
    "7d": [["24h", 1, "d"], ["4d", 4, "d"], ["8d", 8, "d"], ["15d", 15, "d"], ["1mo", 1, "mo"], ["36d", 36, "d"]]
  };
  // The default ranges are the shortest that cover one whole window.
  var DEFAULT_RANGE = { "5h": "6h", "7d": "8d" };
  // From a window plus one on, the axis ends at the reset of the selected
  // row, so the rest of its window lies ahead of now. "24h" extends as a
  // range of the 5-hour window, not as the 1d range of the 7-day window.
  function extendsAhead(kind, name) {
    return (RANGES[kind] || []).some(function (r, i) { return i >= 2 && r[0] === name; });
  }
  // The default row order is the status API's group_order, by quota name;
  // other quotas follow in API order. The status API orders the quota groups
  // of an account the same way.
  var LANE = 22, LANE_GAP = 6, AXIS_H = 22, EVENT_H = 24;
  // Overview row names start after the triangle of a pooled row, and the
  // accounts of an expanded total one step further in. The triangle's click
  // area spans its row's height and this width from the left edge.
  var NAME_X = 18, NAME_INDENT = 16, TOGGLE_W = 22;
  // A rise of this many points between two samples is a reset.
  var RESET_JUMP = 5;
  // Quotas report whole percents; steps this small are a steady decline.
  var QUANTUM = 2;
  // Passive samples are written up to a minute after the value changes. A
  // passive value unchanged for longer than this is held until now when the
  // rate of use is estimated, so a pause shows as one. Active samples come
  // once per poll, so an active value is held only after one and a half
  // sample steps; holding it sooner would level the projection in the
  // second half of every poll interval.
  var HOLD_AFTER = 120;
  // The width of a character of 11px text in the monospace chart font, and
  // the spacing of the values beside the detail chart.
  var CHAR_W = 6.6, LABEL_H = 16;

  // The geometry of the overview drawn last, shared by the detail chart and
  // hovering.
  var chartGeom = null;
  var hoverSource = "";
  var touchReading = null;
  var hoverListeners = [];
  // The row in the detail chart and its readings (readingsOf); hovering
  // either chart snaps to them (snapTime).
  var snapPoints = [], snapRow = null;
  // Within an estimated stretch the pointer snaps to a reading this many
  // pixels away at most.
  var SNAP_PX = 4;

  function cssVar(name) {
    return getComputedStyle(document.documentElement).getPropertyValue(name).trim();
  }

  var LEVEL_VARS = { empty: "--quota-empty-color", low: "--viz-failure", medium: "--quota-medium-color", high: "--viz-success", full: "--quota-full-color" };

  // A rect in the color of a level; an empty one is also striped, with
  // opaque stripes.
  function levelRect(root, attrs, level) {
    var fill = {};
    Object.keys(attrs).forEach(function (name) { fill[name] = attrs[name]; });
    fill.fill = cssVar(LEVEL_VARS[level]);
    root.appendChild(svg("rect", fill));
    if (level !== "empty") return;
    var stripes = {};
    Object.keys(attrs).forEach(function (name) { if (name !== "fill-opacity") stripes[name] = attrs[name]; });
    stripes.fill = "url(#chart-hatch-empty)";
    root.appendChild(svg("rect", stripes));
  }

  function pct(v) { return v == null ? "—" : Math.round(v) + "%"; }

  // name cut with an ellipsis to fit room, as width measures text. A name
  // that starts with the service (prefix, "Antigravity · ") takes its short
  // form (short, "AG · ") instead, and then loses characters at the end of
  // the group label: the service always stays in front, so "Claude / GPT"
  // of an Antigravity account never reads as a Claude account.
  //
  // Group labels have no length limit (Antigravity keeps an unknown one as
  // it is), so the cut is found by binary search: a label of n characters
  // takes about log2(n) measurements, not n. The search takes a longer
  // prefix to be at least as wide as a shorter one, as it is in real fonts.
  // Cuts fall between graphemes, so a letter with its accent or an emoji of
  // several code points stays whole.
  function fitName(name, prefix, room, short, width) {
    if (width(name) <= room) return name;
    var keep = 1;
    if (prefix && short && name.indexOf(prefix) === 0) {
      name = short + name.slice(prefix.length);
      if (width(name) <= room) return name;
      keep = graphemes(short).length + 1;
    }
    var chars = graphemes(name);
    var cut = function (n) { return chars.slice(0, n).join("") + "…"; };
    // The longest n in [keep, length - 1] whose cut fits; keep characters
    // stay even when they do not.
    var lo = keep, hi = Math.max(keep, chars.length - 1);
    while (lo < hi) {
      var mid = Math.ceil((lo + hi) / 2);
      if (width(cut(mid)) <= room) lo = mid;
      else hi = mid - 1;
    }
    // The candidate is measured once more to confirm that it fits, and
    // shortened if it does not.
    while (lo > keep && width(cut(lo)) > room) lo--;
    return cut(lo);
  }

  // The graphemes of text, as the reader sees its characters: by
  // Intl.Segmenter, or by code points where the browser has none.
  var graphemeSegmenter;
  function graphemes(text) {
    if (graphemeSegmenter === undefined) {
      try {
        graphemeSegmenter = typeof Intl !== "undefined" && Intl.Segmenter ? new Intl.Segmenter(undefined, { granularity: "grapheme" }) : null;
      } catch (err) { graphemeSegmenter = null; }
    }
    if (!graphemeSegmenter) return Array.from(text);
    return Array.from(graphemeSegmenter.segment(text), function (part) { return part.segment; });
  }

  // A function (text, size, weight) giving the width of text in the body
  // font, in the chart's units: measured on a canvas, or estimated per
  // character where there is none. The font family is read once, when the
  // function is made for a redraw; the canvas font is set only when the
  // size or weight changes.
  var measureContext = null;
  function textMeasure() {
    if (measureContext === null) {
      try { measureContext = document.createElement("canvas").getContext("2d") || false; } catch (err) { measureContext = false; }
    }
    var context = measureContext;
    if (!context) return function (text, size) { return Array.from(text).length * size * 0.54; };
    var family = getComputedStyle(document.body).fontFamily, font = "";
    return function (text, size, weight) {
      var want = weight + " " + size + "px " + family;
      if (want !== font) context.font = font = want;
      return context.measureText(text).width;
    };
  }

  function fmtDiff(d) { return d == null ? "—" : (d > 0 ? "+" : d < 0 ? "−" : "") + Math.abs(d) + "%"; }

  function unixDate(t) { return new Date(t * 1000); }

  // "5h", "7d" or empty for a window of another length, which the chart
  // does not show.
  function windowKind(series) { return series.kind || ""; }

  // The chart offers the window kinds the accounts report, and those whose
  // loaded history still has a sample in the range of an inactive window,
  // leaving out hidden quota groups; both while none are known, and none
  // while all that are known belong to hidden groups.
  function windowKinds() {
    var seen = {}, known = false, hidden = hiddenGroups();
    (status.accounts || []).forEach(function (a) {
      (a.groups || []).forEach(function (g) {
        (g.windows || []).forEach(function (w) {
          if (!w.kind) return;
          known = true;
          if (!groupHidden(hidden, a.provider, g.source_label)) seen[w.kind] = true;
        });
      });
    });
    ["5h", "7d"].forEach(function (kind) {
      var cached = historyCache[historyKey(kind, kind === chartWindow ? range : rangeFor(kind))];
      if (seen[kind] || !cached) return;
      if (recentSamples(cached.data, kind, hidden)) seen[kind] = true;
      else if (recentSamples(cached.data, kind, {})) known = true;
    });
    var kinds = ["5h", "7d"].filter(function (k) { return seen[k]; });
    return kinds.length || known ? kinds : ["5h", "7d"];
  }

  // The keys of the quota groups of the status, true for one with windows.
  function groupStates() {
    var states = {};
    (status.accounts || []).forEach(function (a) {
      (a.groups || []).forEach(function (g) { if (g.key) states[g.key] = !!(g.windows || []).length; });
    });
    return states;
  }

  // Notes the quota groups of the status (groupStates) and returns true
  // when they changed since the last status: a group came or left, as with
  // an account whose monitoring was turned on or off, or one added or
  // deleted, or a group lost its windows or got them back. The cached
  // histories hold the series of the groups before, such as those of a
  // deleted account, which the history no longer gives, and are dropped. So
  // are the requests under way, sent before: a new generation (historyGen)
  // keeps their responses out of the cache, and no later request joins
  // them. A window that a group no longer reports is no change: its history
  // shows it as inactive.
  var lastGroups = null;
  function noteGroups() {
    var states = groupStates(), before = lastGroups;
    lastGroups = states;
    if (before === null) return false;
    var keys = Object.keys(states), changed = keys.length !== Object.keys(before).length ||
      keys.some(function (key) { return before[key] !== states[key]; });
    if (!changed) return false;
    historyCache = {};
    historyPending = {};
    historyGen++;
    return true;
  }

  // Whether data has a sample in its range of a window of kind, leaving out
  // the quota groups of hidden.
  function recentSamples(data, kind, hidden) {
    var from = new Date(data.from).getTime() / 1000;
    return (data.series || []).some(function (s) {
      return windowKind(s) === kind && !groupHidden(hidden, s.provider, s.source_label) && s.points && s.points.length && s.points[s.points.length - 1][0] >= from;
    });
  }

  // Shows the window buttons of the reported kinds. When the chosen kind is
  // not among them, it switches to the first one and returns true; without
  // any, it keeps the chosen kind, whose chart has no rows.
  function renderWindowButtons() {
    var kinds = windowKinds();
    Array.prototype.forEach.call($("window-buttons").querySelectorAll("button"), function (b) {
      b.hidden = kinds.indexOf(b.getAttribute("data-value")) < 0;
    });
    if (!kinds.length || kinds.indexOf(chartWindow) >= 0) return false;
    chartWindow = kinds[0];
    range = rangeFor(chartWindow);
    pressSegment("window-buttons", chartWindow);
    renderRangeButtons();
    return true;
  }

  function valueAt(points, t) {
    var value = null;
    for (var i = 0; i < points.length; i++) {
      if (points[i][0] <= t) value = points[i];
      else break;
    }
    return value;
  }

  // Samples further apart than a few poll intervals leave a gap, which is
  // drawn as missing data rather than as a held value. Active queries are
  // skipped for up to passive_skip_max_minutes while response headers keep
  // the main windows fresh; windows without header data, such as Fable, then
  // wait that long plus one poll, which is not a gap.
  function gapLimit() {
    var cfg = status && status.config ? status.config : {};
    var poll = Number(cfg.poll_interval_seconds) || 300;
    var limit = sampleStep() * 3.5;
    if (Number(cfg.passive_skip_seconds) > 0) {
      limit = Math.max(limit, (Number(cfg.passive_skip_max_minutes) || 0) * 60 + poll * 1.5);
    }
    return limit;
  }

  // The usual time between two samples: the poll interval, or the bucket of
  // a long range.
  function sampleStep() {
    var cfg = status && status.config ? status.config : {};
    return Math.max(history.bucket_seconds || 0, Number(cfg.poll_interval_seconds) || 300);
  }

  // The weight of an account in a pooled row: the weight set on its card, or
  // the default of its plan.
  function accountWeight(account) {
    var saved = rawConfig.account_weights;
    var weight = saved && typeof saved === "object" ? Number(saved[account.name]) : NaN;
    if (isFinite(weight) && weight > 0) return weight;
    weight = Number(account.default_weight);
    return isFinite(weight) && weight > 0 ? weight : 1;
  }

  // An account's line: its samples, and estimated points where it has no
  // recent reading, so its row shows an estimate there rather than a gap.
  // Every view of the account takes its values from this line: its band
  // and detail curve from the points, its tooltips and the totals it is
  // part of from lineAt, and the right end of the detail chart from the
  // last point (lineEnd).
  //
  // Within one cycle the remaining only falls, and the use in a gap is
  // taken as even. After each sample, up to the next one or, after the
  // last, up to end:
  //
  // - Without a reset in between (resetTimes), where the time is longer
  //   than limit, the line runs straight from the sample to the next one,
  //   never above the first: a response header reads a point above the
  //   usage API, which is not a rise, so the estimated points hold the
  //   first value and the line runs up to the reading only from the last
  //   of them (lineAt). A rise of RESET_JUMP or more, a reset
  //   at an unknown time, holds the first value up to the next sample.
  //   After the last sample the line holds its value.
  // - With resets in between, however short the time, the line holds the
  //   value up to the first reset, is 100% from there to the last one, and
  //   runs straight from 100% to the next sample, or stays at 100% after
  //   the last sample. A next sample read at a reset starts the cycle
  //   itself, so the line holds the value up to it.
  //
  // The estimated points lie at the resets, and where the time is longer
  // than limit at the multiples of step from the later of the sample and
  // from, the left end of the history, but none within half a step of
  // either end; after the last sample the last one is at end. Every bend
  // of the line is a point and the line is straight between them, so the
  // value read off between two points (lineAt) lies on the line drawn
  // through them. Without end, as for an inactive window, the line ends at
  // the last sample. Nothing goes before the first sample.
  //
  // An estimated point is [t, value, 0, value, value, 2]: index 5 is 2 for
  // a point without a reading at its time. A point that starts a cycle has
  // its time at index 6 too (isReset): an estimated point at a reset, a
  // sample read at a reset, or a sample that rises by RESET_JUMP or more
  // without a known reset before it, as [t, value, source, value, value, 0,
  // t].
  function estimateLine(samples, resets, limit, step, from, end) {
    var last = samples[samples.length - 1];
    var known = last ? resetTimes(resets, end != null ? end : last[0]) : [];
    function between(a, b, upTo) { return known.filter(function (r) { return r > a && (upTo ? r <= b : r < b); }); }
    var out = [];
    samples.forEach(function (p, i) {
      var prev = samples[i - 1], next = samples[i + 1], stop = next ? next[0] : end;
      var before = prev ? between(prev[0], p[0], true) : [];
      var starts = before.length ? before[before.length - 1] === p[0] : !!prev && p[1] - prev[1] >= RESET_JUMP;
      out.push(starts ? [p[0], p[1], p[2] || 0, p[1], p[1], 0, p[0]] : p);
      if (stop == null || stop <= p[0]) return;
      var inside = between(p[0], stop, !next), times = inside.slice();
      if (stop - p[0] > limit) {
        for (var t = (Math.floor(Math.max(p[0], from) / step) + 1) * step; t < stop; t += step) {
          if (t - p[0] >= step / 2 && stop - t >= step / 2) times.push(t);
        }
      } else if (!inside.length) return;
      if (!next) times.push(end);
      var first = inside[0], lastReset = inside[inside.length - 1];
      var target = next && known.indexOf(next[0]) < 0 && next[1] - p[1] < RESET_JUMP ? Math.min(p[1], next[1]) : p[1];
      times.sort(function (a, b) { return a - b; });
      times.forEach(function (t, k) {
        if (k && t === times[k - 1]) return;
        var v;
        if (first == null) v = p[1] + (target - p[1]) * (t - p[0]) / (stop - p[0]);
        else if (t < first) v = p[1];
        else if (!next || t <= lastReset) v = 100;
        else v = 100 + (next[1] - 100) * (t - lastReset) / (next[0] - lastReset);
        var q = [t, v, 0, v, v, 2];
        if (inside.indexOf(t) >= 0) q.push(t);
        out.push(q);
      });
    });
    return out;
  }

  // The times an account's window reset, from the history's resets: [t, x]
  // in time order, from the sample at t on the window was due to reset at
  // x, 0 when unknown. A reset counts when it came while it was still the
  // plan, before the next entry or, for the last one, up to end. A plan
  // changed before its time, such as a reset moved later, has none; this
  // holds also where the samples of a long range are bucketed and the
  // change has no sample of its own.
  function resetTimes(resets, end) {
    var out = [];
    (resets || []).forEach(function (r, i) {
      var until = i + 1 < resets.length ? resets[i + 1][0] : end;
      if (r[1] > r[0] && r[1] <= until && out.indexOf(r[1]) < 0) out.push(r[1]);
    });
    return out.sort(function (a, b) { return a - b; });
  }

  // Whether p starts a cycle (estimateLine, pooled). Copies of a point at
  // other times, which hold its value to the end of a line, do not.
  function isReset(p) {
    return p[6] != null && p[6] === p[0];
  }

  // The value of a line (estimateLine, or a floor of one) at time t, as a
  // point. Between two points the line is straight, also between two
  // samples closer than limit, so a total of such lines is straight
  // between its points too (pooled) and is drawn without steps. Before a
  // point that starts a cycle (isReset) the line holds the value up to
  // that point's time instead, and steps there.
  // Where the line is measured, between two samples, up to a reset point
  // and after the last sample for up to limit, the value is measured: the
  // sample itself at its time and where it is held, else [t, value,
  // source, value, value, 0]. Elsewhere it is an estimate, [t, value, 0,
  // value, value, 2].
  // Null before the first point, and after a last sample older than limit.
  // With before, the value just before t: the line steps at a reset, and
  // before reads it from the points before t alone.
  function lineAt(points, t, limit, before) {
    var lo = 0, hi = points.length;
    while (lo < hi) {
      var mid = (lo + hi) >> 1;
      if (before ? points[mid][0] < t : points[mid][0] <= t) lo = mid + 1;
      else hi = mid;
    }
    var a = points[lo - 1], b = points[lo];
    if (!a) return null;
    if (a[5] !== 2) {
      if (t === a[0] || (b && isReset(b))) return a;
      if (!b) return t - a[0] <= limit ? a : null;
    }
    var v = !b || isReset(b) ? a[1] : a[1] + (b[1] - a[1]) * (t - a[0]) / (b[0] - a[0]);
    return a[5] !== 2 && b[5] !== 2 ? [t, v, a[2] || 0, v, v, 0] : [t, v, 0, v, v, 2];
  }

  // Pooled remaining of several accounts: the mean percentage weighted by
  // the accounts' weights, which is the share of the total quota left when
  // the weights match the sizes of the plans. Each account counts with the
  // value of its line (lineAt), estimated where it has no recent sample, or
  // the total would jump to the mean of the others, such as to 100% for a
  // pair whose other account is full. Only accounts with no sample yet are
  // left out. key is "points" or "floor".
  //
  // The total has a point at every point of its accounts' lines, their
  // samples, estimated points and resets. Between two of its points each
  // account is thus straight (lineAt), or held up to a reset, and so is
  // the total; it can only step at a point (lineParts). A point carries the lowest and highest
  // account for the range band, at index 5 0, 1 when some account is
  // estimated and 2 when every one is (pooledAt), and at index 6 its time
  // where an account starts a cycle (isReset), so the total's line breaks
  // there as the account's does.
  function pooled(rows, limit, key) {
    var times = [], reset = {};
    rows.forEach(function (r) {
      r[key].forEach(function (p) {
        times.push(p[0]);
        if (isReset(p)) reset[p[0]] = true;
      });
    });
    times.sort(function (a, b) { return a - b; });
    var out = [];
    times.forEach(function (t, i) {
      if (i && t === times[i - 1]) return;
      var p = pooledAt(rows, t, limit, key);
      if (!p) return;
      if (reset[t]) p.push(t);
      out.push(p);
    });
    return out;
  }

  // The point of a pooled total at time t, as pooled() describes it; null
  // before every account's first sample. Index 5 is 0 when every account
  // is measured at t, 1 when only some are, and 2 when none is. With
  // before, the value just before t (lineAt).
  function pooledAt(rows, t, limit, key, before) {
    var sum = 0, total = 0, lo = 101, hi = -1, estimated = 0, measured = 0;
    rows.forEach(function (r) {
      var p = lineAt(r[key], t, limit, before);
      if (!p) return;
      if (p[5] === 2) estimated++;
      else measured++;
      sum += r.weight * p[1]; total += r.weight; lo = Math.min(lo, p[1]); hi = Math.max(hi, p[1]);
    });
    return total ? [t, sum / total, 0, lo, hi, !estimated ? 0 : measured ? 1 : 2] : null;
  }

  // The lowest readings so far of a total, for its rate of use: at the
  // samples of its accounts, the mean of each account's latest sample
  // (sampleFloor) by weight. Like an account's sampleFloor it comes from
  // the samples alone, without estimates.
  function pooledSamples(rows) {
    var times = [];
    rows.forEach(function (r) { r.sampleFloor.forEach(function (p) { times.push(p[0]); }); });
    times.sort(function (a, b) { return a - b; });
    var out = [];
    times.forEach(function (t, i) {
      if (i && t === times[i - 1]) return;
      var sum = 0, total = 0;
      rows.forEach(function (r) {
        var p = valueAt(r.sampleFloor, t);
        if (p) { sum += r.weight * p[1]; total += r.weight; }
      });
      out.push([t, sum / total, 0]);
    });
    return out;
  }

  // The value of row at time t, as a point whose time is where the hover
  // dot goes: an account's lineAt, a total's pooledAt. Tooltips, the
  // detail line, the band and the pointer all read a row through it, and
  // the values of the accounts at t are what the total is made of. key is
  // "points" (the default) or "floor"; with before, the value just before
  // t. Null where the row has no data at t.
  function rowAt(row, t, limit, key, before) {
    key = key || "points";
    if (row.children) return pooledAt(row.children, t, limit, key, before);
    if (row.inactive && t > row.lastAt) return null;
    return lineAt(row[key], t, limit, before);
  }

  // The points of row with a reading at their time, where the pointer and
  // the arrow keys stop: a total's at the samples of its accounts.
  function readingsOf(row) {
    if (!row.children) return row.points.filter(function (p) { return p[5] !== 2; });
    var at = {};
    row.children.forEach(function (c) { c.points.forEach(function (p) { if (p[5] !== 2) at[p[0]] = true; }); });
    return row.points.filter(function (p) { return at[p[0]]; });
  }

  // The lowest remaining so far in each cycle. Response headers report a
  // point more than active queries (51 against 50), which near a threshold
  // flips the band's color for a moment; a rise by a reset starts a new
  // cycle. Unlike declining(), which averages 50 and 51 to 50.5, this keeps
  // the lower reading. A point that starts a cycle (isReset) starts one
  // here too, such as at a reset from 96%.
  function cycleFloor(points) {
    var low = null;
    return points.map(function (p) {
      low = low == null || p[1] - low >= RESET_JUMP || isReset(p) ? p[1] : Math.min(low, p[1]);
      var q = p.slice();
      q[1] = low;
      return q;
    });
  }

  // One row per quota group label. A label with several accounts becomes a
  // pooled row that expands into one row per account. points are the
  // account's line up to now (estimateLine), samples the samples alone.
  // floor and sampleFloor hold them as cycleFloor() leaves them, for the
  // band and the rate of use.
  //
  // A window shows while the status still reports it, or while it has a
  // sample in the chosen range. A window that only has samples is inactive,
  // such as the 5-hour window of an account whose plan no longer has one:
  // it gets a row of its own after the label's row, is left out of the
  // total and of "lowest first", and shows no projection or even pace.
  //
  // Rows follow the order of the cards: a label takes the place of its
  // first account, and labels of the same account keep the group_order of
  // the status API, so Gemini stays before Claude / GPT within Antigravity.
  //
  // Quota groups of hiddenGroups get no rows, so they count in no total
  // and not in "lowest first".
  function chartRows() {
    var info = {}, accountOf = {}, emailOf = {}, current = [], shared = sharedGroups(status.accounts), hidden = hiddenGroups();
    status.accounts.forEach(function (a, index) {
      accountOf["auth|" + a.auth_index] = index;
      emailOf[a.auth_index] = a.email || a.name;
      (a.groups || []).forEach(function (g) {
        accountOf["group|" + g.key] = index;
        (g.windows || []).forEach(function (w) {
          var reset = parseTime(w.reset);
          // A reported window without a reset has reset 0; see paceSegments.
          info[g.key + "|" + w.id] = { email: a.email || a.name, reset: reset ? reset.getTime() / 1000 : 0, weight: accountWeight(a), remaining: w.remaining };
          if (w.kind === historyWindow) current.push({ group: g.key, window: w.id, window_label: w.short, kind: w.kind, label: g.label,
            source_label: g.source_label, provider: a.provider, auth_index: a.auth_index, points: [], resets: [] });
        });
      });
    });
    var limit = gapLimit(), step = sampleStep();
    var from = new Date(history.from).getTime() / 1000, to = new Date(history.to).getTime() / 1000;
    var byLabel = {}, order = [], seen = {};
    // A window the status reports without samples in the history, such as
    // one not queried within the range, still gets its row, with the current
    // reading and no data on the time axis.
    var series = history.series.filter(function (s) { return s.points && s.points.length; });
    series.forEach(function (s) { seen[s.group + "|" + s.window] = true; });
    history.series.forEach(function (s) { if (!seen[s.group + "|" + s.window]) seen[s.group + "|" + s.window] = s; });
    series = series.concat(current.filter(function (s) { return seen[s.group + "|" + s.window] !== true; }).map(function (s) {
      var empty = seen[s.group + "|" + s.window];
      if (empty && Array.isArray(empty.resets)) s.resets = empty.resets;
      return s;
    }));
    series.forEach(function (s, seq) {
      if (windowKind(s) !== historyWindow || groupHidden(hidden, s.provider, s.source_label)) return;
      var meta = info[s.group + "|" + s.window];
      var lastPoint = s.points[s.points.length - 1];
      // Only the sample before the range can lie before it, so the last
      // sample tells whether any falls in the range.
      if (!meta && lastPoint[0] < from) return;
      // A window with its own label, such as "7 Day Opus" next to the
      // 7-day window of the same group label, gets a row of its own.
      var extra = s.window_label && s.window_label !== historyWindow ? " · " + s.window_label : "";
      var source = (s.source_label || s.label) + extra;
      var id = s.provider + "|" + source;
      var account = accountOf["group|" + s.group];
      if (account === undefined) account = accountOf["auth|" + s.auth_index];
      if (!byLabel[id]) { byLabel[id] = []; order.push(id); }
      var title = groupName(shared[s.group], s.label), total = groupName(shared[s.group], s.source_label || s.label);
      var resets = Array.isArray(s.resets) ? s.resets : [];
      // An inactive window has no data after its last sample.
      var points = estimateLine(s.points, resets, limit, step, from - step, meta ? to : null);
      byLabel[id].push({ id: s.group + "|" + s.window, name: title.name + extra, prefix: title.prefix, short: title.short, source: source,
        total: { name: total.name + extra, prefix: total.prefix, short: total.short },
        sub: meta ? meta.email : emailOf[s.auth_index] || s.auth_index || "", group: s.group, inactive: !meta, lastAt: lastPoint ? lastPoint[0] : null,
        points: points, floor: cycleFloor(points), samples: s.points, sampleFloor: cycleFloor(s.points), resets: resets,
        reset: meta ? meta.reset : null, weight: meta ? meta.weight : 1, last: lastPoint ? lastPoint[1] : meta ? meta.remaining : null,
        account: account === undefined ? status.accounts.length + seq : account, seq: seq });
    });
    var lowFirst = chartSort === "low";
    var groupOrder = status.group_order || [];
    var byAccount = function (a, b) { return (a.account - b.account) || (a.seq - b.seq); };
    var byLast = function (a, b) { return (a.last - b.last) || byAccount(a, b); };
    var units = order.map(function (id, index) {
      var kids = byLabel[id];
      var live = kids.filter(function (k) { return !k.inactive; }).sort(lowFirst ? byLast : byAccount);
      var gone = kids.filter(function (k) { return k.inactive; }).sort(byAccount);
      var rank = groupOrder.indexOf(kids[0].source);
      if (rank < 0) rank = groupOrder.length + index;
      var first = (live.length ? live : gone).reduce(function (min, k) { return Math.min(min, k.account); }, Infinity);
      var main = live.length > 1 ? pooledRow(id, live, limit) : live[0] || null;
      return { main: main, gone: gone, account: first, rank: rank };
    });
    // "lowest first" puts the labels whose windows are all inactive last.
    units.sort(function (a, b) {
      if (lowFirst && (a.main || b.main)) {
        if (!a.main || !b.main) return a.main ? -1 : 1;
        if (a.main.last !== b.main.last) return a.main.last - b.main.last;
      }
      return (a.account - b.account) || (a.rank - b.rank);
    });
    var rows = [];
    units.forEach(function (u) {
      if (u.main) rows.push(u.main);
      rows.push.apply(rows, u.gone);
    });
    return rows;
  }

  // The total of the active accounts of a label.
  function pooledRow(id, kids, limit) {
    // The next reset of the accounts; a reset that has passed, of a window
    // not opened again or not queried since, is not the next one.
    var now = Date.now() / 1000;
    var resets = kids.map(function (k) { return k.reset; }).filter(function (t) { return t > now; });
    var weights = kids.reduce(function (sum, k) { return sum + k.weight; }, 0);
    // The title of the total, as groupName gives it for the label the
    // accounts share; an account that names its service decides.
    var title = (kids.filter(function (k) { return k.total.prefix; })[0] || kids[0]).total;
    return { id: "group:" + id, name: title.name, prefix: title.prefix, short: title.short, children: kids,
      points: pooled(kids, limit, "points"), floor: pooled(kids, limit, "floor"), sampleFloor: pooledSamples(kids),
      last: kids.reduce(function (sum, k) { return sum + k.weight * k.last; }, 0) / weights,
      reset: resets.length ? Math.min.apply(null, resets) : null, groups: kids.map(function (k) { return k.group; }) };
  }

  function findRow(rows, id) {
    var hit = null;
    rows.forEach(function (r) {
      if (r.id === id) hit = r;
      (r.children || []).forEach(function (c) { if (c.id === id) hit = c; });
    });
    return hit;
  }

  // The right end of the time axis: for a range that extends ahead, the
  // reset of the selected row's window (the earliest account's for a pooled
  // row), otherwise now. Without a reset still to come, such as a 5-hour
  // window no request has opened yet, it is now.
  function axisEnd(row) {
    var from = new Date(history.from).getTime() / 1000, now = new Date(history.to).getTime() / 1000;
    if (!extendsAhead(historyWindow, historyRange) || !row || !row.reset || row.reset <= now || row.reset - now >= now - from) return now;
    return row.reset;
  }

  // The axis spans the chosen range and ends at end. The history covers the
  // range up to now, so an axis that ends later leaves out its oldest part.
  function geometry(width, end) {
    var now = new Date(history.to).getTime() / 1000;
    var to = end || now, from = to - (now - new Date(history.from).getTime() / 1000);
    // Stack the names and counters above narrow bands. Both charts then
    // need only the margins for the y-axis and the values beside the line.
    var stacked = width < 760;
    var labelW = stacked ? 46 : 190, rightW = stacked ? 52 : 136;
    var plotW = width - labelW - rightW;
    return { from: from, to: to, now: now, width: width, stacked: stacked, labelW: labelW, rightW: rightW, plotW: plotW,
      x: function (t) { return labelW + (t - from) / (to - from) * plotW; },
      t: function (px) { return from + (px - labelW) / plotW * (to - from); } };
  }

  // Tick steps of the time axis, in seconds. A step divides a day or is a
  // whole number of days, so ticks fall on the same clock times every day.
  var TICK_STEPS = [600, 1800, 3600, 2 * 3600, 3 * 3600, 4 * 3600, 6 * 3600, 12 * 3600, 86400, 2 * 86400, 5 * 86400, 7 * 86400, 14 * 86400];
  // Room for a tick label ("15:00" or "11/14", five characters), with
  // space between labels.
  var TICK_LABEL_W = 5 * CHAR_W + 10;

  // The ticks of the time axis: the step the range calls for, or a longer
  // one where the labels would overlap in a narrow chart.
  function chartTicks(g) {
    var span = g.to - g.from;
    var step = span <= 3600 ? 600 : span <= 3 * 3600 ? 1800 : span <= 6 * 3600 ? 3600 : span <= 12 * 3600 ? 2 * 3600 : span <= 2 * 86400 ? 4 * 3600 : span <= 8 * 86400 ? 86400 : span <= 15 * 86400 ? 2 * 86400 : 5 * 86400;
    for (var i = 0; i < TICK_STEPS.length && (TICK_STEPS[i] < step || g.plotW * TICK_STEPS[i] / span < TICK_LABEL_W); i++) {}
    if (i < TICK_STEPS.length) step = TICK_STEPS[i];
    // The ticks fall on the local clock (wall seconds): every day's
    // midnight, or the same clock times, also across a daylight saving
    // change, which makes a day 23 or 25 hours long. A time the change
    // skips has no tick; one it repeats has a tick each time it comes,
    // as the hour after a change back, whose clock times start over
    // (New York on 2026-11-01: 01:50 EDT, then 01:00 EST). Each offset
    // the range has (sampled at its ends and in between, so that two
    // changes within a long range count too) gives the clock times that
    // fall under it.
    var offsets = {}, sample = Math.max(3600, span / 48);
    for (var at = g.from; at < g.to; at += sample) offsets[offsetSeconds(unixDate(at))] = true;
    offsets[offsetSeconds(unixDate(g.to))] = true;
    var list = [];
    Object.keys(offsets).forEach(function (key) {
      var offset = Number(key);
      for (var wall = Math.ceil((g.from + offset) / step) * step; wall - offset <= g.to; wall += step) {
        var t = wall - offset;
        if (t >= g.from && offsetSeconds(unixDate(t)) === offset) list.push(t);
      }
    });
    list = list.sort(function (a, b) { return a - b; }).filter(function (t, i, all) { return i === 0 || t !== all[i - 1]; });
    return { list: list, label: function (t) { return span <= 2 * 86400 ? fmtClock(unixDate(t)) : fmtDay(unixDate(t)); } };
  }

  // Contiguous stretches of samples; each ends at its last sample plus one
  // gap limit, or at "now" when that is sooner.
  function runs(points, limit, end) {
    var out = [], cur = [];
    points.forEach(function (p) {
      if (cur.length && p[0] - cur[cur.length - 1][0] > limit) { out.push(cur); cur = []; }
      cur.push(p);
    });
    if (cur.length) out.push(cur);
    return out.map(function (r, i) {
      var last = r[r.length - 1][0];
      var stop = i === out.length - 1 ? Math.min(end, last + limit) : last + Math.min(limit, 300);
      return { pts: r, start: r[0][0], end: Math.max(stop, last) };
    });
  }

  function hatchPattern(root) {
    var defs = svg("defs", {});
    var pattern = svg("pattern", { id: "chart-hatch", width: 6, height: 6, patternUnits: "userSpaceOnUse", patternTransform: "rotate(45)" });
    pattern.appendChild(svg("rect", { width: 2, height: 6, fill: cssVar("--chart-hatch") }));
    defs.appendChild(pattern);
    var empty = svg("pattern", { id: "chart-hatch-empty", width: 6, height: 6, patternUnits: "userSpaceOnUse", patternTransform: "rotate(45)" });
    empty.appendChild(svg("rect", { width: 2.5, height: 6, fill: cssVar("--quota-empty-stripe") }));
    defs.appendChild(empty);
    var blur = svg("filter", { id: "mask-blur", x: "-10%", y: "-60%", width: "120%", height: "220%" });
    blur.appendChild(svg("feGaussianBlur", { stdDeviation: 3.5 }));
    defs.appendChild(blur);
    root.appendChild(defs);
    return defs;
  }

  var SVG_NS = "http://www.w3.org/2000/svg";
  function svg(tag, attrs) {
    var node = document.createElementNS(SVG_NS, tag);
    Object.keys(attrs || {}).forEach(function (name) { node.setAttribute(name, attrs[name]); });
    return node;
  }

  function svgText(attrs, text) {
    var node = svg("text", attrs);
    node.textContent = text;
    return node;
  }

  // Hatching from a to b, cut to the axis: missing data, and the time after
  // now, which has none yet.
  function hatchRect(root, g, a, b, y0, height) {
    a = Math.max(a, g.from);
    if (g.x(b) - g.x(a) > 1) root.appendChild(svg("rect", { x: g.x(a), y: y0, width: g.x(b) - g.x(a), height: height, fill: "url(#chart-hatch)" }));
  }

  // The start of the hatching after the last stretch: now, or the end of
  // the data when it stopped before.
  function dataEnd(g, cursor, limit) { return cursor < g.now - limit ? cursor : g.now; }

  // A band of solid color per quota level. Samples merge while the level
  // stays the same, and edges snap to whole pixels so neighbours leave no seam.
  // The band shows row's floor. Measured and estimated stretches (estimateLine,
  // pooled) look the same and merge too: the band shows the level, while the
  // tooltips mark an estimate and the detail chart draws it at 0.7 opacity. The
  // band of an inactive window ends at its last sample, and the rest is hatched
  // as missing data.
  function drawBand(root, g, row, y0, limit, bandH) {
    var cursor = g.from, points = row.floor, inactive = row.inactive;
    runs(points, limit, inactive && points.length ? points[points.length - 1][0] : g.now).forEach(function (run) {
      if (run.start > cursor + limit) hatchRect(root, g, cursor, run.start, y0, bandH);
      cursor = run.end;
      var segments = [];
      run.pts.forEach(function (p, i) {
        var end = i + 1 < run.pts.length ? run.pts[i + 1][0] : run.end;
        var level = quotaLevel(p[1]), last = segments[segments.length - 1];
        if (last && last.level === level) last.end = end;
        else segments.push({ start: Math.max(g.from, p[0]), end: end, level: level });
      });
      segments.forEach(function (seg) {
        if (seg.end <= g.from) return;
        var x0 = Math.round(g.x(seg.start)), x1 = Math.max(x0 + 1, Math.round(g.x(seg.end)));
        levelRect(root, { x: x0, y: y0, width: x1 - x0, height: bandH, "fill-opacity": seg.level === "empty" ? 0.95 : 0.8, "shape-rendering": "crispEdges" }, seg.level);
      });
    });
    hatchRect(root, g, inactive ? cursor : dataEnd(g, cursor, limit), g.to, y0, bandH);
  }

  function ignitionEvents(g) {
    return (history.events || []).map(function (ev) {
      return { t: new Date(ev.time).getTime() / 1000, failed: ev.kind === "ignite_failed" || ev.kind === "ignite_paused",
        event: ev, group: ev.group };
    }).filter(function (ev) { return ev.t >= g.from; });
  }

  // An ignition in a tooltip: its time, label and detail.
  function noteNodes(item) {
    var nodes = eventMasked(item.event), hasLabel = eventParts(item.event).label !== "—";
    return [document.createTextNode(fmtClock(unixDate(item.t)) + " ")].concat(
      hasLabel ? nodes.label.concat([document.createTextNode(" ")]) : [], nodes.detail);
  }

  function placeTip(tip, box, g, t, top) {
    var width = box.clientWidth, x = g.x(t) * width / g.width;
    var room = width - tip.offsetWidth, left = x + 14;
    if (left > room) left = x - 14 - tip.offsetWidth;
    tip.style.left = Math.max(0, Math.min(room, left)) + "px";
    // On a phone the tooltip may fit on neither side of the crosshair.
    if (hoverSource === "detail") {
      var rect = box.getBoundingClientRect(), h = tip.offsetHeight;
      if (left < 0) top = rect.top >= h ? -h : rect.height;
      // During a redraw the plot may have scrolled out of view. Keep its
      // tooltip with it instead of floating over another section.
      var visible = Math.max(0, Math.min(window.innerHeight - h, rect.top + top));
      top = Math.max(-h, Math.min(rect.height, visible - rect.top));
    }
    tip.style.top = top + "px";
  }

  function tipRow(tip, text, value, strong) {
    tip.appendChild(el("div", { class: "row" + (strong ? " strong" : "") }, [
      el("span", { class: "key" + (value != null ? " fill-" + quotaLevel(value) : "") }),
      el("span", { class: "name" }, maskedNodes(text)),
      el("span", { class: "value", text: value != null ? pct(value) : translate("no_data") })
    ]));
  }

  // The name of an account row in a tooltip at the value p of its line:
  // indented under its total, with a suffix where the value is estimated.
  function accountTipText(row, p) {
    return "　" + row.sub + (p && p[5] ? translate("estimated_suffix") : "");
  }

  // Overview: one band per row on a shared time axis, the ignition lane
  // below, and a crosshair shared with the detail chart.
  function renderOverview(rows, box, end) {
    var g = chartGeom = geometry(Math.max(260, box.clientWidth || 800), end);
    var limit = gapLimit();
    var flat = [];
    rows.forEach(function (r) {
      flat.push({ row: r, depth: 0 });
      if (r.children && chartExpanded[r.id]) r.children.forEach(function (c) { flat.push({ row: c, depth: 1 }); });
    });
    var bandH = g.stacked ? 13 : LANE, above = g.stacked ? 22 : 0;
    var rx = g.stacked ? g.width - 124 : g.width - g.rightW + 14;
    var rowH = g.stacked ? 44 : LANE + LANE_GAP;
    var ey = AXIS_H + flat.length * rowH + 4;
    var height = ey + above + EVENT_H + 2;
    var root = svg("svg", { viewBox: "0 0 " + g.width + " " + height, role: "img", "aria-label": translate("overview_aria") });
    hatchPattern(root);
    var ticks = chartTicks(g);
    ticks.list.forEach(function (t) {
      root.appendChild(svgText({ x: g.x(t), y: 13, "text-anchor": "middle", "font-size": 11, fill: cssVar("--text-tertiary") }, ticks.label(t)));
      if (!g.stacked) root.appendChild(svg("line", { x1: g.x(t), x2: g.x(t), y1: AXIS_H - 4, y2: height - 4, stroke: cssVar("--border-color"), "stroke-dasharray": "2 4" }));
    });
    var rowY = {}, textWidth = textMeasure();
    flat.forEach(function (f, i) {
      var r = f.row, y0 = AXIS_H + i * rowH;
      rowY[r.id] = y0;
      var selected = chartSelected === r.id;
      if (selected) root.appendChild(svg("rect", { x: 0, y: y0 - 3, width: g.width, height: rowH, rx: 6, fill: cssVar("--chart-select") }));
      // The triangle of a pooled row sits at the left edge; the names of all
      // rows line up after it, and the accounts of an expanded total one
      // step further in.
      if (r.children) root.appendChild(svgText({ x: 4, y: y0 + 15, "font-size": 10, fill: cssVar("--text-tertiary") }, chartExpanded[r.id] ? "▾" : "▸"));
      var nameX = NAME_X + f.depth * NAME_INDENT;
      // Row names are semibold (.row-name in page.css); a pooled row keeps
      // room for its account count after the name.
      var size = f.depth ? 12 : 13, measure = function (text) { return textWidth(text, size, 600); };
      var count = r.children ? "×" + r.children.length : "", countW = count ? textWidth(count, 11, 400) + 6 : 0;
      var room = (g.stacked ? rx : g.labelW) - nameX - 6 - countW;
      var name = f.depth ? fitName(r.sub, "", room, "", measure) : fitName(r.name, r.prefix, room, r.short, measure);
      root.appendChild(svgSensitive(svgText({ x: nameX, y: y0 + 15, "font-size": f.depth ? 12 : 13, "font-weight": f.depth ? 400 : 600,
        fill: cssVar(f.depth ? "--text-secondary" : "--text-primary"), "class": "row-name" }, name), f.depth || hasSecret(f.depth ? r.sub : r.name)));
      if (count) root.appendChild(svgText({ x: nameX + measure(name) + 6, y: y0 + 15, "font-size": 11, fill: cssVar("--text-tertiary") }, count));
      root.appendChild(svg("rect", { x: g.labelW, y: y0 + above, width: g.plotW, height: bandH, rx: 4, fill: cssVar("--chart-lane") }));
      drawBand(root, g, r, y0 + above, limit, bandH);
      if (r.inactive) {
        root.appendChild(svgText({ x: rx, y: y0 + 15, "font-size": 12, fill: cssVar("--text-tertiary"), "class": "row-name" }, translate("inactive")));
      } else {
        levelRect(root, { x: rx, y: y0 + 7, width: 8, height: 8, rx: 2 }, quotaLevel(r.last));
        root.appendChild(svgText({ x: rx + 14, y: y0 + 15, "font-size": 13, "font-weight": 650, fill: cssVar("--text-primary") }, pct(r.last)));
      }
      if (r.reset && !r.inactive) root.appendChild(svgText({ x: g.width - 2, y: y0 + 15, "font-size": 11, "text-anchor": "end", fill: cssVar("--text-tertiary") },
        "↻" + fmtCountdown(r.reset * 1000 - Date.now())));
      var hit = svg("rect", { x: 0, y: y0 - 3, width: g.width, height: rowH, fill: "transparent", style: "cursor:pointer" });
      hit.addEventListener("click", function () {
        if (r.children && chartSelected === r.id) {
          chartExpanded[r.id] = !chartExpanded[r.id];
          saveGroupExpanded(r.id);
        }
        chartSelected = r.id;
        renderChart();
      });
      hit.addEventListener("pointermove", function (e) { hoverAt(e, root, r.id, "overview"); });
      root.appendChild(hit);
      // The triangle selects its row and expands or collapses it in one
      // click. Its area lies over the row's, so a click reaches only one.
      if (r.children) {
        var toggle = svg("rect", { x: 0, y: y0 - 3, width: g.stacked ? 36 : TOGGLE_W, height: rowH, fill: "transparent", style: "cursor:pointer" });
        toggle.addEventListener("click", function () {
          chartExpanded[r.id] = !chartExpanded[r.id];
          saveGroupExpanded(r.id);
          chartSelected = r.id;
          renderChart();
        });
        toggle.addEventListener("pointermove", function (e) { hoverAt(e, root, r.id, "overview"); });
        root.appendChild(toggle);
      }
    });

    // Ignitions at the same moment merge into one mark with a count.
    var cy = ey + above + 9;
    root.appendChild(svgText({ x: 4, y: ey + 13, "font-size": 12, fill: cssVar("--text-tertiary"), "class": "row-name" }, translate("ignition_lane")));
    root.appendChild(svg("line", { x1: g.labelW, x2: g.labelW + g.plotW, y1: cy, y2: cy, stroke: cssVar("--border-color") }));
    var events = ignitionEvents(g), clusters = [];
    events.slice().sort(function (a, b) { return a.t - b.t; }).forEach(function (ev) {
      var last = clusters[clusters.length - 1];
      if (last && g.x(ev.t) - g.x(last.t) < 26) { last.n++; last.failed = last.failed || ev.failed; }
      else clusters.push({ t: ev.t, n: 1, failed: ev.failed });
    });
    clusters.forEach(function (c) {
      var x = g.x(c.t);
      if (c.n > 1) root.appendChild(svgText({ x: x + 6, y: cy + 4, "font-size": 10, fill: cssVar("--text-tertiary") }, "×" + c.n));
      if (c.failed) root.appendChild(svg("path", { d: "M" + (x - 4) + " " + (cy - 4) + "L" + (x + 4) + " " + (cy + 4) + "M" + (x + 4) + " " + (cy - 4) + "L" + (x - 4) + " " + (cy + 4),
        stroke: cssVar("--viz-failure"), "stroke-width": 2.2, "stroke-linecap": "round" }));
      else root.appendChild(svg("circle", { cx: x, cy: cy, r: 3.5, fill: cssVar("--viz-success"), stroke: cssVar("--bg-primary"), "stroke-width": 1.5 }));
    });
    var failed = events.filter(function (ev) { return ev.failed; }).length;
    root.appendChild(svgText({ x: g.width - 2, y: ey + 13, "font-size": 11, "text-anchor": "end", fill: cssVar(failed ? "--viz-failure" : "--text-tertiary") },
      translate("lane_ok", events.length - failed) + (failed ? translate("lane_failed", failed) : "")));
    var eventHit = svg("rect", { x: g.labelW, y: ey + above - 2, width: g.plotW, height: 22, fill: "transparent" });
    eventHit.addEventListener("pointermove", function (e) { hoverAt(e, root, null, "overview"); });
    root.appendChild(eventHit);

    var cross = svg("line", { y1: AXIS_H - 4, y2: height - 4, stroke: cssVar("--text-tertiary"), "stroke-width": 1, visibility: "hidden", "pointer-events": "none" });
    root.appendChild(cross);
    root.addEventListener("pointerleave", function () { setHover(null); });
    box.appendChild(root);
    var tip = el("div", { class: "tooltip", hidden: true });
    box.appendChild(tip);

    hoverListeners.push(function (t, rowId) {
      if (t == null) { cross.setAttribute("visibility", "hidden"); tip.hidden = true; return; }
      cross.setAttribute("x1", g.x(t)); cross.setAttribute("x2", g.x(t)); cross.setAttribute("visibility", "visible");
      // After now only the detail chart has values, its projection.
      if (hoverSource !== "overview" || t > g.now) { tip.hidden = true; return; }
      clear(tip);
      tip.appendChild(el("div", { class: "time", text: fmtDateTime(unixDate(t)) }));
      // An estimated value (see estimateLine and pooled) is marked as such.
      function account(row, strong) {
        var p = rowAt(row, t, limit);
        tipRow(tip, accountTipText(row, p), p ? p[1] : null, strong);
      }
      flat.forEach(function (f) {
        var r = f.row;
        if (f.depth) { account(r, r.id === rowId); return; }
        var p = rowAt(r, t, limit);
        var suffix = (r.children ? translate("total_suffix") : r.inactive ? translate("inactive_suffix") : "") + (p && p[5] ? translate("estimated_suffix") : "");
        tipRow(tip, r.name + suffix, p ? p[1] : null, r.id === rowId);
        if (r.children && !chartExpanded[r.id]) {
          r.children.slice(0, 5).forEach(function (c) { account(c, false); });
          if (r.children.length > 5) tip.appendChild(el("div", { class: "row muted", text: translate("more_accounts", r.children.length - 5) }));
        }
      });
      var near = (g.to - g.from) / g.plotW * 8;
      events.forEach(function (ev) {
        if (Math.abs(ev.t - t) <= near) tip.appendChild(el("div", { class: "note" + (ev.failed ? " failed" : "") }, noteNodes(ev)));
      });
      tip.hidden = false;
      var scale = box.clientWidth / g.width;
      placeTip(tip, box, g, t, (rowY[rowId] != null ? rowY[rowId] + rowH : ey + above + EVENT_H) * scale);
    });
  }

  // Straight from point to point, as an estimate is between its points.
  function straightPath(xy) {
    return xy.map(function (p, i) { return (i ? "L" : "M") + p[0] + " " + p[1]; }).join("");
  }

  // Monotone cubic (Fritsch-Carlson): smooth, but never overshoots the
  // samples, so a quota that only falls is never drawn rising.
  function monotonePath(xy) {
    var n = xy.length;
    if (n < 3) return xy.map(function (p, i) { return (i ? "L" : "M") + p[0] + " " + p[1]; }).join("");
    var dx = [], m = [], tg = [], i;
    for (i = 0; i < n - 1; i++) { dx[i] = xy[i + 1][0] - xy[i][0]; m[i] = dx[i] ? (xy[i + 1][1] - xy[i][1]) / dx[i] : 0; }
    tg[0] = m[0]; tg[n - 1] = m[n - 2];
    for (i = 1; i < n - 1; i++) tg[i] = m[i - 1] * m[i] <= 0 ? 0 : (m[i - 1] + m[i]) / 2;
    for (i = 0; i < n - 1; i++) {
      if (!m[i]) { tg[i] = tg[i + 1] = 0; continue; }
      var a = tg[i] / m[i], b = tg[i + 1] / m[i], h = a * a + b * b;
      if (h > 9) { var k = 3 / Math.sqrt(h); tg[i] = k * a * m[i]; tg[i + 1] = k * b * m[i]; }
    }
    var d = "M" + xy[0][0] + " " + xy[0][1];
    for (i = 0; i < n - 1; i++) {
      var third = dx[i] / 3;
      d += "C" + (xy[i][0] + third) + " " + (xy[i][1] + tg[i] * third) + " " + (xy[i + 1][0] - third) + " " +
        (xy[i + 1][1] - tg[i + 1] * third) + " " + xy[i + 1][0] + " " + xy[i + 1][1];
    }
    return d;
  }

  // Within one window a quota only falls, but active queries and response
  // headers can disagree by a point and round differently, so samples step
  // back up for a moment. Pool adjacent violators to the closest
  // non-increasing sequence; a curve through the raw samples would show
  // each reversal as a notch.
  function declining(pts, key) {
    var blocks = [];
    pts.forEach(function (p) {
      blocks.push({ sum: p[key], n: 1 });
      while (blocks.length > 1) {
        var top = blocks[blocks.length - 1], prev = blocks[blocks.length - 2];
        if (top.sum / top.n <= prev.sum / prev.n) break;
        prev.sum += top.sum; prev.n += top.n;
        blocks.pop();
      }
    });
    var out = [], i = 0;
    blocks.forEach(function (b) {
      for (var j = 0; j < b.n; j++, i++) {
        var p = pts[i].slice();
        p[key] = b.sum / b.n;
        out.push(p);
      }
    });
    return out;
  }

  // Keep the first sample of every value, and the last sample of a plateau
  // only when a real drop follows it: 62, 61, 60 is a steady decline, while
  // 100 held for an hour and then 80 is a burst of use.
  function curvePoints(pts, key) {
    return pts.filter(function (p, i) {
      if (i === 0 || i === pts.length - 1 || p[key] !== pts[i - 1][key]) return true;
      return Math.abs(pts[i + 1][key] - p[key]) > QUANTUM;
    });
  }

  // Split a line into runs of measured and estimated stretches (index 5,
  // see estimateLine and pooled). A stretch is estimated where either end is,
  // and neighbouring runs share their end point, so the line stays joined.
  function estimatedRuns(pts) {
    var runs = [];
    for (var i = 0; i + 1 < pts.length; i++) {
      var estimated = !!(pts[i][5] || pts[i + 1][5]), run = runs[runs.length - 1];
      if (run && run.estimated === estimated) run.pts.push(pts[i + 1]);
      else runs.push({ estimated: estimated, pts: [pts[i], pts[i + 1]] });
    }
    return runs.length ? runs : [{ estimated: !!(pts[0] && pts[0][5]), pts: pts }];
  }

  // The points the detail chart draws a stretch of a row's line through
  // (runs), in parts. Between two points the line is straight, an
  // account's as a total's (lineAt, pooled), and it can only step at a
  // point: up to a reset, or, in a total, where an account starts to
  // report. before(t) gives the value just before t (rowAt with before).
  // Where the line is estimated next to a point and steps there, a point
  // at the same time with the value before it comes first, so the line
  // drawn steps where lineAt does rather than sloping towards the next
  // value. Between readings the steps are left out, as the smoothed curve
  // leaves them out.
  //
  // A part ends at a point that starts a cycle (isReset), and where any of
  // the keys rises by RESET_JUMP or more, such as a total where an account
  // starts to report: the part ends there with the value before it, and
  // the next part starts at the point. Every such time is in resets.
  function lineParts(pts, before, keys) {
    var parts = [[pts[0]]], resets = [];
    for (var i = 1; i < pts.length; i++) {
      var p = pts[i], prev = pts[i - 1], part = parts[parts.length - 1];
      var q = p[0] > prev[0] ? before(p[0]) : null;
      var left = q ? [p[0], q[1], 0, q[3] != null ? q[3] : q[1], q[4] != null ? q[4] : q[1], q[5] || 0] : [p[0]].concat(prev.slice(1, 6));
      var up = isReset(p) || keys.some(function (k) { return p[k] - left[k] >= RESET_JUMP; });
      var step = (prev[5] || p[5] || left[5]) && keys.some(function (k) { return Math.abs(p[k] - left[k]) > 1e-9; });
      if (up || step) part.push(left);
      if (up) {
        parts.push([p]);
        resets.push(p[0]);
      } else part.push(p);
    }
    return { parts: parts, resets: resets };
  }

  // A part of a line (lineParts) as drawn, in runs of estimated and
  // measured stretches (estimatedRuns): an estimated run straight between
  // its points, as lineAt reads it; a run of readings fitted to a
  // non-increasing sequence (declining) and smoothed (monotonePath). xy
  // places a point, key is its value.
  function drawnRuns(part, key, xy) {
    return estimatedRuns(part).map(function (run) {
      var pts = run.estimated ? run.pts : curvePoints(declining(run.pts, key), key);
      var at = pts.map(function (p) { return xy(p[0], p[key]); });
      if (at.length === 1) at.push([at[0][0] + 1, at[0][1]]);
      return { estimated: run.estimated, xy: at, d: run.estimated ? straightPath(at) : monotonePath(at) };
    });
  }

  var WINDOW_SECONDS = { "5h": 5 * 3600, "7d": 7 * 86400 };
  // A current reset this many seconds from the last one in the history is a
  // new reset the history does not hold yet.
  var RESET_DRIFT = 60;
  // A reset this close to one window length after its reading is a
  // placeholder of a window that has not started, if the next reading moves
  // it on by the time passed, within the same tolerance. The engine judges
  // rolling placeholders with the same 120 s.
  var SLIDE_TOLERANCE = 120;

  // The even pace of one account's window, as segments [a, b, x]: from a to
  // b the pace is 100 × (x − t) / length, falling to 0% at the reset x. A
  // segment with x = 0 is a window that has not started, full at 100%.
  // resets lists [t, x] in time order: from the sample at t on, the window
  // was due to reset at x, 0 when unknown. Each entry draws from t, or one
  // window length before x when that is later, until the next entry or x.
  // A window reset early gets a new entry, so the line of the old reset
  // stops there instead of being squeezed down to 0%. Where the reset is
  // unknown, the window has not started: the pace is 100% until the next
  // entry, or without one up to the end of the axis. A rolling placeholder
  // (slidingReset) is also 100% until the next entry, instead of a sawtooth
  // that falls for one poll interval and jumps back to 100%. current is the
  // reset in the status, 0 when the status reports the window without a
  // reset, or null when it does not report the window. When it differs from
  // the last entry, the history does not hold it yet, and it applies from
  // now: a new reset draws from now, an unknown one is 100% from now on.
  // points are the account's samples [t, remaining], for slidingReset.
  // The last entry of a run of placeholders has no next one that moves it
  // on, and is drawn as a window. Where it still looks like one, its reset
  // one window length after it, before the next entry and with no quota
  // used up to that entry, its segment carries true as the 5th element,
  // for trimPace; the reset of the next entry tells whether the window
  // started there.
  function paceSegments(resets, length, current, now, points) {
    var list = (resets || []).filter(function (r) { return Array.isArray(r) && isFinite(r[0]) && isFinite(r[1]); });
    var last = list[list.length - 1];
    var lastKnown = !!last && last[1] > 0;
    if (current != null && isFinite(current) && (!last || now >= last[0])) {
      if (current > 0 ? !lastKnown || Math.abs(current - last[1]) > RESET_DRIFT : !last || lastKnown) list = list.concat([[now, current > 0 ? current : 0]]);
    }
    var out = [];
    if (!(length > 0)) return out;
    var unused = unusedBetween(points), rolling = false;
    // A segment cut by an unknown reset leaves out its end, the time from
    // which the reset is unknown, as the 4th element.
    list.forEach(function (r, i) {
      var x = r[1], next = list[i + 1], after = rolling;
      rolling = x > 0 && slidingReset(r, next, length, unused);
      if (!(x > 0) || rolling) {
        var end = next ? next[0] : Infinity;
        if (end > r[0]) out.push([r[0], end, 0, false]);
        return;
      }
      var a = Math.max(r[0], x - length), b = next ? Math.min(next[0], x) : x;
      if (!(b > a)) return;
      var segment = [a, b, x, !!next && !(next[1] > 0) && next[0] <= x];
      if (after && next && next[1] > 0 && next[0] < x && Math.abs(x - r[0] - length) <= SLIDE_TOLERANCE && unused(r[0], next[0])) segment.push(true);
      out.push(segment);
    });
    return out;
  }

  // Whether the entry r of the resets is a rolling placeholder: its reset is
  // one window length after it, the next entry moves the reset on by the
  // time passed between them before it came due, and no quota was used
  // meanwhile. A window that ran to its reset, such as one started by an
  // ignition that left it at 100%, is no placeholder. The last entry has no
  // next one to tell, so it is never a placeholder.
  function slidingReset(r, next, length, unused) {
    if (!next || !(next[1] > 0) || next[0] >= r[1] || Math.abs(r[1] - r[0] - length) > SLIDE_TOLERANCE) return false;
    var moved = next[1] - r[1];
    return moved > RESET_DRIFT && Math.abs(moved - (next[0] - r[0])) <= SLIDE_TOLERANCE && unused(r[0], next[0]);
  }

  // A test whether every sample from a up to b is at 100%, true without
  // samples. The calls must come in time order with ranges that do not
  // overlap, so all of them together read each sample about once.
  function unusedBetween(points) {
    var pts = points || [], k = 0;
    return function (a, b) {
      while (k < pts.length && pts[k][0] < a) k++;
      for (var j = k; j < pts.length && pts[j][0] < b; j++) {
        if (!(pts[j][1] >= 100)) return false;
      }
      return true;
    };
  }

  // Where a line of the even pace starts after its cycle began, because
  // the reset was unknown before or moved within the cycle, it extends
  // back to the start of the cycle. The start is the latest cycle boundary
  // seen since one window length (and RESET_DRIFT) before its reset: a rise
  // of the samples by a reset (RESET_JUMP), or a reset that came due
  // (resets, the times of resetTimes) up to the start of the line, however
  // little the samples rose there. A rise at the first sample of the line
  // is its start, with no extension: without a reset that came due in the
  // gap before it, the samples tell no earlier time. Without either, the
  // start is one window length before the reset, at 100%. A reset moved
  // before its time, or a rolling placeholder, never came due, so it is no
  // boundary. Where the same line (a reset within RESET_DRIFT) was drawn
  // before, such as a reset unknown for a while, the extension starts
  // where it ended, so the two never run over each other; a reset that
  // wavers by seconds extends nothing. The extensions are [a, b, x] like
  // the segments of paceSegments; trimPace leaves out the 100% of a window
  // that has not started where they overlap it, and a line of another
  // reset stays as it is.
  function paceExtensions(segments, points, length, resets) {
    var out = [];
    points = points || [];
    segments.forEach(function (s, i) {
      // A window that has not started is full: no line to extend.
      if (!(s[2] > 0)) return;
      var since = s[2] - length;
      if (s[0] <= since + RESET_DRIFT) return;
      var start = null, due = resets || [];
      // A rise counts at the reset that came due since the sample before
      // it, as the line of estimateLine rises there, or else at its sample;
      // never before the window length.
      for (var k = 1; k < points.length && points[k][0] <= s[0]; k++) {
        if (points[k][0] < since - RESET_DRIFT || points[k][1] - points[k - 1][1] < RESET_JUMP) continue;
        start = points[k][0];
        due.forEach(function (r) {
          if (r > points[k - 1][0] && r <= points[k][0]) start = r >= since - RESET_DRIFT ? r : Math.min(since, points[k][0]);
        });
      }
      due.forEach(function (r) {
        if (r >= since - RESET_DRIFT && r <= s[0] && (start == null || r > start)) start = r;
      });
      if (start == null) start = since;
      for (var j = 0; j < i; j++) {
        var p = segments[j];
        if (p[2] > 0 && Math.abs(p[2] - s[2]) <= RESET_DRIFT && p[1] > start) start = p[1];
      }
      if (start < s[0]) out.push([start, s[0], s[2]]);
    });
    return out;
  }

  // segments of paceSegments without the 100% of a window that has not
  // started (x = 0) where an extension (paceExtensions) runs: the
  // extension tells that the window had started there, and the two lines
  // would contradict each other. The last of a run of placeholders (the
  // 5th element) is left out the same way where the extension of the line
  // right after it runs. Other segments of a known reset stay.
  function trimPace(segments, extensions) {
    var out = [];
    segments.forEach(function (s) {
      var parts = [s];
      extensions.forEach(function (e) {
        if (s[2] > 0 && !(s[4] && e[1] === s[1])) return;
        var kept = [];
        parts.forEach(function (p) {
          if (p[1] <= e[0] || p[0] >= e[1]) { kept.push(p); return; }
          if (p[0] < e[0]) kept.push([p[0], e[0], p[2], false]);
          if (p[1] > e[1]) kept.push([e[1], p[1], p[2], p[3]]);
        });
        parts = kept;
      });
      out.push.apply(out, parts);
    });
    return out;
  }

  // The even pace at t, or null outside the segments. Where two segments
  // meet, the later one counts; a line cut where the reset becomes unknown
  // leaves that moment to the 100% that follows.
  function paceAt(segments, length, t) {
    var value = null;
    segments.forEach(function (s) {
      if (t >= s[0] && (s[3] ? t < s[1] : t <= s[1])) value = s[2] > 0 ? 100 * (s[2] - t) / length : 100;
    });
    return value;
  }

  // The even pace of a total: the mean of its accounts' even pace weighted
  // like the total, only while every account has one. An idle account has
  // one, 100%, so only an account without resets breaks the total. parts
  // are {weight, segments}.
  function pooledPace(parts, length, t) {
    var sum = 0, total = 0;
    for (var i = 0; i < parts.length; i++) {
      var value = paceAt(parts[i].segments, length, t);
      if (value == null) return null;
      sum += parts[i].weight * value;
      total += parts[i].weight;
    }
    return total ? sum / total : null;
  }

  // The extended even pace of a total (paceExtensions): where any account
  // has an extension, the mean with the extensions in place of the lines
  // they extend, while every account has a value. parts are {weight,
  // segments, extensions}.
  function extendedPace(parts, length, t) {
    var sum = 0, total = 0, used = false;
    for (var i = 0; i < parts.length; i++) {
      var value = null;
      parts[i].extensions.forEach(function (e) { if (t >= e[0] && t <= e[1]) value = 100 * (e[2] - t) / length; });
      if (value != null) used = true;
      else value = paceAt(parts[i].segments, length, t);
      if (value == null) return null;
      sum += parts[i].weight * value;
      total += parts[i].weight;
    }
    return used && total ? sum / total : null;
  }

  // The even pace of a row: at(t) is its value, null where it has none,
  // extended(t) the value of its extensions back to the cycle start, and
  // breaks are the times where either can bend or jump. A pooled row
  // combines the even pace of its accounts, each from its own resets.
  // Where an extension replaces an account's 100% (trimPace), at(t) of
  // the account, and so of its total, has no value.
  function rowPace(row, now) {
    var length = WINDOW_SECONDS[historyWindow];
    var parts = !length ? [] : (row.children || [row]).map(function (r) {
      var segments = paceSegments(r.resets, length, r.reset, now, r.samples);
      var extensions = paceExtensions(segments, r.samples, length, resetTimes(r.resets, now));
      return { weight: row.children ? r.weight : 1, segments: trimPace(segments, extensions), extensions: extensions };
    });
    var breaks = [];
    parts.forEach(function (part) {
      part.segments.forEach(function (s) { breaks.push(s[0], s[1]); });
      part.extensions.forEach(function (e) { breaks.push(e[0], e[1]); });
    });
    return { breaks: breaks, at: function (t) { return parts.length ? pooledPace(parts, length, t) : null; },
      extended: function (t) { return parts.length ? extendedPace(parts, length, t) : null; } };
  }

  // The least-squares line through pts[a..b]: its slope per second and the
  // largest distance of a sample from it, in points.
  function lineFit(pts, a, b) {
    var n = b - a + 1, t0 = pts[a][0], st = 0, sv = 0, stt = 0, stv = 0, i, t;
    for (i = a; i <= b; i++) {
      t = pts[i][0] - t0;
      st += t; sv += pts[i][1]; stt += t * t; stv += t * pts[i][1];
    }
    var d = n * stt - st * st, slope = d ? (n * stv - st * sv) / d : 0, base = (sv - slope * st) / n, error = 0;
    for (i = a; i <= b; i++) error = Math.max(error, Math.abs(base + slope * (pts[i][0] - t0) - pts[i][1]));
    return { slope: slope, error: error };
  }

  // The current rate of use, in points per second, from a bottom-up
  // piecewise linear fit: neighbouring pieces merge, the closest fit first,
  // while one line stays within QUANTUM points of all their samples. Steps
  // of whole percents then fit as one line, while a pause or a change in the
  // rate of use starts a new piece, so how far back the rate looks depends
  // on the samples. The slope between two samples of a staircase would be
  // zero or a whole point in a moment.
  function recentSlope(pts) {
    if (pts.length < 2) return 0;
    var pieces = [], costs = [], i, j;
    for (i = 0; i + 1 < pts.length; i++) pieces.push([i, i + 1]);
    function cost(k) { return lineFit(pts, pieces[k][0], pieces[k + 1][1]).error; }
    for (i = 0; i + 1 < pieces.length; i++) costs.push(cost(i));
    while (costs.length) {
      for (j = 0, i = 1; i < costs.length; i++) if (costs[i] < costs[j]) j = i;
      if (costs[j] > QUANTUM) break;
      pieces.splice(j, 2, [pieces[j][0], pieces[j + 1][1]]);
      costs.splice(j, 1);
      if (j < costs.length) costs[j] = cost(j);
      if (j > 0) costs[j - 1] = cost(j - 1);
    }
    var last = pieces[pieces.length - 1];
    return lineFit(pts, last[0], last[1]).slope;
  }

  // The current rate of a 5-hour window, in points per second (rate): the
  // recent slope of this cycle's lowest readings so far (sampleFloor, and
  // pooledSamples for a total), which leave out the estimates. held tells
  // whether the latest value counts until now, as a pause.
  function currentRate(row, now) {
    var floor = row.sampleFloor, start = 0;
    if (!floor.length) return { rate: null, held: false };
    for (var i = 1; i < floor.length; i++) if (floor[i][1] > floor[i - 1][1]) start = i;
    var pts = floor.slice(start), tail = pts[pts.length - 1];
    var held = now - tail[0] > (tail[2] === 1 ? HOLD_AFTER : Math.max(HOLD_AFTER, sampleStep() * 1.5));
    if (held) pts.push([now, tail[1]]);
    return { rate: recentSlope(pts), held: held };
  }

  // The rate of a 7-day window, in points per second: what this cycle has
  // used so far, from its lowest reading (cycleFloor), over the time since it
  // began, its reset less the window. The hours without use count too, so
  // the rate follows the daily rhythm of use rather than its latest hours.
  // A pooled row averages the rates of its accounts by their weights, each
  // from its own reset, over the accounts with a cycle under way and a
  // sample in it. The estimates of estimateLine do not count. Null when
  // there is none.
  function cycleRate(row, now) {
    var length = WINDOW_SECONDS[historyWindow], sum = 0, total = 0;
    (row.children || [row]).forEach(function (r) {
      var floor = r.sampleFloor, start = r.reset - length, low = floor[floor.length - 1];
      if (!low || !r.reset || start >= now || r.reset <= now || low[0] < start) return;
      sum += r.weight * (100 - low[1]) / (now - start);
      total += r.weight;
    });
    return total ? -sum / total : null;
  }

  // The projection: from the latest value along the rate of use until the
  // quota runs out (out) or the window resets, with what is left then
  // (left). A 5-hour window keeps its current rate; a 7-day window, whose
  // use comes in daily bursts, takes the rate of its cycle so far. A rate
  // that does not fall stays level. It starts (t0) where the line of samples
  // ends, now; for a 5-hour window whose rate does not yet hold the latest
  // value until now, at the latest sample, so the line does not level off
  // before a projection that still falls. Null without a reset ahead on the
  // axis, without current data, with nothing left, without a rate, or when
  // the latest value is estimated (estimateLine, pooled).
  function projection(row, g, lastRun, limit) {
    var last = row.points[row.points.length - 1];
    if (g.to <= g.now || !lastRun || lastRun.end < g.now - limit || !(last[1] > 0)) return null;
    if (last[5]) return null;
    var rate, t0 = lastRun.end;
    if (historyWindow === "7d") rate = cycleRate(row, g.now);
    else {
      var current = currentRate(row, g.now);
      rate = current.rate;
      if (!current.held) t0 = last[0];
    }
    if (rate == null) return null;
    var slope = Math.min(0, rate), v0 = last[1];
    var out = slope < 0 ? t0 + v0 / -slope : Infinity;
    return { t0: t0, v0: v0, end: Math.min(out, g.to), out: out <= g.to ? out : null, left: out <= g.to ? 0 : v0 + slope * (g.to - t0),
      at: function (t) { return t < t0 || t > g.to ? null : Math.max(0, v0 + slope * (t - t0)); } };
  }

  // Detail: the selected row as a smoothed line that breaks at resets, the
  // even pace by the scheduled resets (rowPace) and, when the axis reaches ahead, the
  // projection at the current rate. A pooled row adds a band from its
  // lowest to its highest account.
  function renderDetail(row, head, box) {
    var g = chartGeom, limit = gapLimit();
    // The pointer and the arrow keys stop at readings only, not at the
    // estimated points without one; see snapTime.
    var marks = snapPoints = readingsOf(row);
    snapRow = row;
    var group = !!row.children;
    // An inactive window ends at its last sample, without projection or
    // even pace.
    var stretches = runs(row.points, limit, row.inactive ? row.lastAt : g.now);
    var lastRun = stretches[stretches.length - 1];
    var ahead = row.inactive ? null : projection(row, g, lastRun, limit);
    // The line and the band of a total, in parts that break at resets
    // (lineParts). One account resetting raises a total by its share; the
    // total line breaks there as the account's does. Each stretch holds
    // its last value to its end so the line reaches it; the last stretch
    // only to the start of the projection.
    function before(t) { return rowAt(row, t, limit, "points", true); }
    var pieces = stretches.map(function (run) {
      var end = ahead && run === lastRun ? ahead.t0 : run.end;
      function held(split) {
        var part = split.parts[split.parts.length - 1], tail = part[part.length - 1];
        if (end > tail[0]) part.push([end].concat(tail.slice(1, 6)));
        return split;
      }
      return { line: held(lineParts(run.pts, before, [1])), band: group ? held(lineParts(run.pts, before, [3, 4])) : null };
    });
    var resets = [];
    pieces.forEach(function (piece) { resets = resets.concat(piece.line.resets); });
    var even = row.inactive ? { breaks: [], at: function () { return null; }, extended: function () { return null; } } : rowPace(row, g.now);

    head.appendChild(el("span", { class: "detail-name" }, maskedNodes(row.name).concat([" · " + translate(historyWindow === "5h" ? "quota_5h" : "quota_7d")])));
    if (row.inactive) head.appendChild(badge("muted", translate("inactive")));
    head.appendChild(el("span", { class: "muted" + (group ? "" : " " + SENSITIVE), text: group ? translate("pooled_note", row.children.length) : row.sub }));
    head.appendChild(el("span", { class: "detail-tools" }, [maskButton(), snapshotButton("snapshot_detail", function () { return [$("chart-detail-wrap")]; })]));
    var stats = el("div", { class: "detail-stats" });
    head.appendChild(stats);
    if (row.inactive) {
      stats.appendChild(el("span", { class: "detail-stat" }, [document.createTextNode(translate("stat_last")),
        el("strong", { text: pct(row.last) + (row.lastAt != null ? " · " + fmtDateTime(unixDate(row.lastAt)) : "") })]));
    }
    // The difference from the even pace: green with more left than the pace
    // leaves, red with less.
    var pace = even.at(g.now), diff = pace == null ? null : Math.round(row.last - pace);
    (row.inactive ? [] : [[translate(group ? "stat_total" : "stat_current"), pct(row.last)], [translate("stat_pace"), pct(pace)],
      [translate("stat_diff"), fmtDiff(diff), diff > 0 ? "ahead" : diff < 0 ? "behind" : ""],
      [translate("stat_to_reset"), row.reset ? fmtCountdown(row.reset * 1000 - Date.now()) : "—"]]).forEach(function (stat) {
      stats.appendChild(el("span", { class: "detail-stat" }, [document.createTextNode(stat[0]), el("strong", { class: stat[2] || null, text: stat[1] })]));
    });

    var H = 206, top = 22, bottom = 24, plotH = H - top - bottom;
    function y(v) { return top + (1 - v / 100) * plotH; }
    var spoken = masked && hasSecret(row.name) ? accountAlias(row.account) : row.name;
    var root = svg("svg", { viewBox: "0 0 " + g.width + " " + H, role: "img", "aria-label": translate("detail_aria", spoken) });
    var defs = hatchPattern(root);
    var fade = svg("linearGradient", { id: "chart-fade", x1: 0, x2: 0, y1: 0, y2: 1 });
    fade.appendChild(svg("stop", { offset: "0%", "stop-color": cssVar("--text-secondary"), "stop-opacity": 0.18 }));
    fade.appendChild(svg("stop", { offset: "100%", "stop-color": cssVar("--text-secondary"), "stop-opacity": 0 }));
    defs.appendChild(fade);
    // Samples before the start of an axis that ends ahead of now lie left of
    // the plot; the lines are cut at its edge.
    var clip = svg("clipPath", { id: "chart-plot" });
    clip.appendChild(svg("rect", { x: g.labelW, y: 0, width: g.plotW, height: H }));
    defs.appendChild(clip);
    [0, 50, 100].forEach(function (v) {
      root.appendChild(svg("line", { x1: g.labelW, x2: g.labelW + g.plotW, y1: y(v), y2: y(v), stroke: cssVar(v ? "--border-color" : "--border-primary"), "stroke-dasharray": v ? "2 4" : "none" }));
      root.appendChild(svgText({ x: g.labelW - 8, y: y(v) + 4, "text-anchor": "end", "font-size": 11, fill: cssVar("--text-tertiary") }, v + "%"));
    });
    var low = status.config ? Number(status.config.low_threshold) : 0;
    if (low > 0 && low < 100) {
      root.appendChild(svg("line", { x1: g.labelW, x2: g.labelW + g.plotW, y1: y(low), y2: y(low), stroke: cssVar("--viz-failure"), "stroke-opacity": 0.5, "stroke-dasharray": "4 4" }));
      root.appendChild(svgText({ x: g.labelW - 8, y: y(low) + 4, "text-anchor": "end", "font-size": 11, fill: cssVar("--viz-failure") }, axisPercent(low)));
    }
    // The time the projection runs out goes on the time axis, in place of the
    // tick labels it would cover.
    var outLabel = null;
    if (ahead && ahead.out != null) {
      var outText = historyWindow === "7d" ? fmtDateTime(unixDate(ahead.out)) : fmtClock(unixDate(ahead.out));
      var outW = outText.length * CHAR_W;
      outLabel = { text: outText, w: outW, x: Math.max(g.labelW + outW / 2, Math.min(g.width - outW / 2, g.x(ahead.out))) };
    }
    // A tick at the edge of the plot keeps its label but not its grid line,
    // which would run beside the edge line.
    var ticks = chartTicks(g);
    ticks.list.forEach(function (t) {
      var tx = g.x(t);
      if (tx > g.labelW + 4 && tx < g.labelW + g.plotW - 4) {
        root.appendChild(svg("line", { x1: tx, x2: tx, y1: top, y2: top + plotH, stroke: cssVar("--border-color"), "stroke-dasharray": "2 4" }));
      }
      var text = ticks.label(t);
      if (outLabel && Math.abs(g.x(t) - outLabel.x) < (outLabel.w + text.length * CHAR_W) / 2 + 6) return;
      root.appendChild(svgText({ x: g.x(t), y: H - 6, "text-anchor": "middle", "font-size": 11, fill: cssVar("--text-tertiary") }, text));
    });

    var cursor = g.from;
    stretches.forEach(function (run) {
      if (run.start > cursor + limit) hatchRect(root, g, cursor, run.start, top, plotH);
      cursor = run.end;
    });
    // With a projection, the hatching starts where it does, the end of the line.
    hatchRect(root, g, ahead ? ahead.t0 : row.inactive ? cursor : dataEnd(g, cursor, limit), g.to, top, plotH);
    // The first stretch on the axis: a sample before it, from before the
    // range, can form a stretch of its own that ends left of the axis.
    // A window without samples on the axis has no data up to now.
    var firstIn = stretches.filter(function (run) { return run.end > g.from; })[0];
    if (!firstIn || firstIn.start > g.from + limit) {
      root.appendChild(svgText({ x: (g.x(g.from) + g.x(firstIn ? firstIn.start : Math.min(g.now, g.to))) / 2, y: top + plotH / 2 + 4, "text-anchor": "middle", "font-size": 12,
        fill: cssVar("--text-tertiary"), "class": "row-name" }, translate("no_data")));
    }

    // The edges of the plot, solid like the 0% line, over the hatching and
    // beneath the lines and their marks.
    [g.labelW, g.labelW + g.plotW].forEach(function (x) {
      root.appendChild(svg("line", { x1: x, x2: x, y1: top, y2: top + plotH, stroke: cssVar("--border-primary") }));
    });

    var plot = svg("g", { "clip-path": "url(#chart-plot)" });
    root.appendChild(plot);
    // Drawn first, so the even-pace line lies beneath the curves. It is
    // straight between two breaks, and its value just inside each end
    // decides whether it continues from the previous piece or jumps.
    var times = [g.from, g.to].concat(even.breaks.filter(function (t) { return t > g.from && t < g.to; })).sort(function (a, b) { return a - b; });
    function pacePath(at) {
      var d = "", end = null;
      for (var k = 0; k + 1 < times.length; k++) {
        var a = times[k], b = times[k + 1], inset = Math.min(1, (b - a) / 4);
        if (b - a <= 0) continue;
        var va = at(a + inset), vb = at(b - inset);
        if (va == null || vb == null) { end = null; continue; }
        if (end == null || Math.abs(end - va) > 0.5) d += "M" + g.x(a) + " " + y(va);
        d += "L" + g.x(b) + " " + y(vb);
        end = vb;
      }
      return d;
    }
    var paceD = pacePath(even.at), extendedD = pacePath(even.extended);
    if (paceD) plot.appendChild(svg("path", { d: paceD, fill: "none", stroke: cssVar("--text-tertiary"), "stroke-opacity": 0.8, "stroke-width": 1.5, "stroke-dasharray": "6 4" }));
    // The extension back to the cycle start: dash-dot, apart from the
    // dashes of the even pace and the dots of the projection.
    if (extendedD) plot.appendChild(svg("path", { d: extendedD, fill: "none", stroke: cssVar("--text-tertiary"), "stroke-opacity": 0.8, "stroke-width": 1.5, "stroke-dasharray": "8 3 1.5 3" }));
    $("legend-pace-extended").hidden = !extendedD;
    // The band of a total is explained in the legend, which keeps the
    // heading to one short line.
    $("legend-band").hidden = !group;
    var estimatedShown = false;
    function place(t, v) { return [g.x(t), y(v)]; }
    pieces.forEach(function (piece) {
      // The band from the lowest account to the highest: the upper edge
      // forward, the lower one back, each drawn as the line is.
      if (group) piece.band.parts.forEach(function (part) {
        if (part.length < 2) return;
        var upper = drawnRuns(part, 4, place).map(function (run) { return run.d; });
        var lower = drawnRuns(part, 3, place).reverse().map(function (run) {
          var back = run.xy.slice().reverse();
          return run.estimated ? straightPath(back) : monotonePath(back);
        });
        var d = upper.concat(lower).map(function (s, k) { return k ? s.replace(/^M/, "L") : s; }).join("");
        plot.appendChild(svg("path", { d: d + "Z", fill: cssVar("--text-secondary"), "fill-opacity": 0.13 }));
      });
      // Each part starts at its reset, so the return to full is a break in
      // the line rather than a slope that never happened. Estimated
      // stretches (estimateLine, and a total with an account's share
      // estimated, pooled) are solid at 0.7 opacity, and straight between
      // their points, as lineAt and the tooltips read them.
      piece.line.parts.forEach(function (part) {
        drawnRuns(part, 1, place).forEach(function (run) {
          var d = run.d, ends = run.xy;
          if (!group) plot.appendChild(svg("path", { d: d + "L" + ends[ends.length - 1][0] + " " + y(0) + "L" + ends[0][0] + " " + y(0) + "Z", fill: "url(#chart-fade)" }));
          var line = { d: d, fill: "none", stroke: cssVar("--text-primary"), "stroke-width": 2, "stroke-linejoin": "round", "stroke-linecap": "round" };
          if (run.estimated) line["stroke-opacity"] = 0.7;
          plot.appendChild(svg("path", line));
          if (run.estimated) estimatedShown = true;
        });
      });
    });
    // Like the extension's, the legend explains estimated stretches only when drawn.
    $("legend-estimated").hidden = !estimatedShown;
    var lastLabel = -99;
    resets.forEach(function (t) {
      if (t < g.from) return;
      var x = g.x(t);
      root.appendChild(svg("line", { x1: x, x2: x, y1: top - 4, y2: top + plotH, stroke: cssVar("--text-tertiary"), "stroke-opacity": 0.7, "stroke-dasharray": "3 3" }));
      if (x - lastLabel > 52) {
        root.appendChild(svgText({ x: x, y: top - 8, "text-anchor": "middle", "font-size": 11, fill: cssVar("--text-tertiary") }, "↻ " + fmtClock(unixDate(t))));
        lastLabel = x;
      }
    });
    var groups = group ? row.groups : [row.group];
    ignitionEvents(g).forEach(function (ev) {
      if (groups.indexOf(ev.group) < 0) return;
      var x = g.x(ev.t), base = top + plotH;
      if (ev.failed) root.appendChild(svg("path", { d: "M" + (x - 4) + " " + (base - 8) + "L" + (x + 4) + " " + base + "M" + (x + 4) + " " + (base - 8) + "L" + (x - 4) + " " + base,
        stroke: cssVar("--viz-failure"), "stroke-width": 2.2, "stroke-linecap": "round" }));
      else root.appendChild(svg("path", { d: "M" + x + " " + (base - 7) + "L" + (x + 4) + " " + base + "L" + (x - 4) + " " + base + "Z", fill: cssVar("--viz-success") }));
    });
    // The projection ends where the quota runs out, with the time on the
    // time axis, or at the reset, the right end of the plot, with what is
    // left beside it.
    var rightX = g.labelW + g.plotW + 10;
    if (ahead) {
      var px = g.x(ahead.end), py = y(ahead.out != null ? 0 : ahead.left);
      root.appendChild(svg("line", { x1: g.x(ahead.t0), y1: y(ahead.v0), x2: px, y2: py, stroke: cssVar("--text-primary"), "stroke-opacity": 0.75,
        "stroke-width": 2, "stroke-dasharray": "1 4", "stroke-linecap": "round" }));
      root.appendChild(svg("circle", { cx: px, cy: py, r: 3, fill: cssVar("--text-primary"), stroke: cssVar("--bg-primary"), "stroke-width": 1.5 }));
      if (outLabel) root.appendChild(svgText({ x: outLabel.x, y: H - 6, "text-anchor": "middle", "font-size": 11, "font-weight": 650, fill: cssVar("--text-primary") }, outLabel.text));
      else root.appendChild(svgText({ x: rightX, y: py + 4, "font-size": 12, "font-weight": 650, fill: cssVar("--text-secondary") }, pct(ahead.left)));
    }
    // The dot marks the latest value where it is measured; an estimate
    // there, also of some accounts of a total, ends the line without one,
    // as without a projection.
    var last = row.points[row.points.length - 1];
    if (last && !last[5] && !row.inactive && lastRun.end >= g.now - limit) {
      root.appendChild(svg("circle", { cx: g.x(ahead ? ahead.t0 : lastRun.end), cy: y(last[1]), r: 4, fill: cssVar("--text-primary"), stroke: cssVar("--bg-primary"), "stroke-width": 2 }));
    }
    // An axis that ends now shows the current value and the even pace at the
    // ends of their lines, with the difference between them. The difference
    // sits halfway, and values too close to it move apart. The current value
    // is where the line ends (lineEnd).
    if (g.to <= g.now && !row.inactive) {
      var endValue = lineEnd(row);
      var endDiff = pace == null ? null : Math.round(endValue - pace);
      var yNow = y(endValue), yPace = pace == null ? null : y(pace);
      if (yPace == null) root.appendChild(svgText({ x: rightX, y: yNow + 4, "font-size": 13, "font-weight": 650, fill: cssVar("--text-primary") }, pct(endValue)));
      else {
        var mid = (yNow + yPace) / 2, upper = yNow <= yPace;
        var yA = Math.min(upper ? yNow : yPace, mid - LABEL_H), yB = Math.max(upper ? yPace : yNow, mid + LABEL_H);
        var shift = Math.max(0, top - yA) - Math.max(0, yB - (top + plotH));
        root.appendChild(svgText({ x: rightX, y: (upper ? yA : yB) + shift + 4, "font-size": 13, "font-weight": 650, fill: cssVar("--text-primary") }, pct(endValue)));
        root.appendChild(svgText({ x: rightX, y: (upper ? yB : yA) + shift + 4, "font-size": 12, fill: cssVar("--text-tertiary") }, pct(pace)));
        root.appendChild(svgText({ x: rightX, y: mid + shift + 4, "font-size": 12, "font-weight": 650,
          fill: cssVar(endDiff > 0 ? "--viz-success" : endDiff < 0 ? "--viz-failure" : "--text-secondary") }, fmtDiff(endDiff)));
      }
    }

    var cross = svg("line", { y1: top, y2: top + plotH, stroke: cssVar("--text-tertiary"), visibility: "hidden", "pointer-events": "none" });
    root.appendChild(cross);
    var dot = svg("circle", { r: 4, fill: cssVar("--text-primary"), stroke: cssVar("--bg-primary"), "stroke-width": 2, visibility: "hidden", "pointer-events": "none" });
    root.appendChild(dot);
    var hit = svg("rect", { x: g.labelW, y: top, width: g.plotW, height: plotH, fill: "transparent", tabindex: "0",
      "aria-label": translate("detail_keys") });
    // A touch pointer leaves on release. Keep its reading until another
    // tap. Let the browser take vertical scrolling and pinch zoom.
    hit.addEventListener("pointerdown", function (e) {
      if (e.pointerType !== "touch") return;
      e.preventDefault(); // Mouse focus would replace this time with the last sample.
      hoverAt(e, root, row.id, "detail");
    });
    hit.addEventListener("pointermove", function (e) { hoverAt(e, root, row.id, "detail"); });
    hit.addEventListener("pointercancel", function () { setHover(null); });
    root.appendChild(hit);
    root.addEventListener("pointerleave", function (e) { if (e.pointerType !== "touch") setHover(null); });
    box.appendChild(root);
    var tip = el("div", { class: "tooltip", hidden: true });
    box.appendChild(tip);

    // Keyboard: step through the readings on the axis.
    var keyIndex = -1, first = 0;
    while (first < marks.length - 1 && marks[first][0] < g.from) first++;
    function showSample(i) {
      if (i < first || i >= marks.length) return;
      keyIndex = i;
      hoverSource = "detail";
      setHover(marks[i][0], row.id);
    }
    hit.addEventListener("focus", function () { showSample(keyIndex < 0 ? marks.length - 1 : keyIndex); });
    hit.addEventListener("blur", function () { setHover(null); });
    hit.addEventListener("keydown", function (e) {
      if (e.key === "ArrowLeft") { showSample(Math.max(first, keyIndex - 1)); e.preventDefault(); }
      if (e.key === "ArrowRight") { showSample(Math.min(marks.length - 1, keyIndex + 1)); e.preventDefault(); }
    });

    function paceRow(t) {
      var value = even.at(t), extended = even.extended(t);
      if (value != null) tip.appendChild(el("div", { class: "row pace" }, [el("span", { class: "key" }),
        el("span", { class: "name", text: translate("pace_reference") }), el("span", { class: "value", text: pct(value) })]));
      if (extended != null) tip.appendChild(el("div", { class: "row pace extended" }, [el("span", { class: "key" }),
        el("span", { class: "name", text: translate("pace_extended") }), el("span", { class: "value", text: pct(extended) })]));
    }

    hoverListeners.push(function (t) {
      if (t == null) { cross.setAttribute("visibility", "hidden"); dot.setAttribute("visibility", "hidden"); tip.hidden = true; return; }
      cross.setAttribute("x1", g.x(t)); cross.setAttribute("x2", g.x(t)); cross.setAttribute("visibility", "visible");
      // After now: the projection and the even pace at the pointer's time.
      if (t > g.now) {
        var projected = ahead ? ahead.at(t) : null;
        if (projected != null) { dot.setAttribute("cx", g.x(t)); dot.setAttribute("cy", y(projected)); dot.setAttribute("visibility", "visible"); }
        else dot.setAttribute("visibility", "hidden");
        if (hoverSource !== "detail") { tip.hidden = true; return; }
        clear(tip);
        tip.appendChild(el("div", { class: "time", text: fmtDateTime(unixDate(t)) }));
        tip.appendChild(el("div", { class: "row projection strong" }, [el("span", { class: "key" }),
          el("span", { class: "name", text: translate("projected_" + historyWindow) }), el("span", { class: "value", text: pct(projected) })]));
        paceRow(t);
        tip.hidden = false;
        placeTip(tip, box, g, t, 6);
        return;
      }
      var p = rowAt(row, t, limit);
      if (p) { dot.setAttribute("cx", g.x(p[0])); dot.setAttribute("cy", y(p[1])); dot.setAttribute("visibility", "visible"); }
      else dot.setAttribute("visibility", "hidden");
      if (hoverSource !== "detail") { tip.hidden = true; return; }
      clear(tip);
      tip.appendChild(el("div", { class: "time", text: fmtDateTime(unixDate(t)) }));
      if (group) {
        tipRow(tip, translate("total") + (p && p[5] ? translate("estimated_suffix") : ""), p ? p[1] : null, true);
        row.children.slice(0, 6).forEach(function (c) {
          var q = rowAt(c, t, limit);
          tipRow(tip, accountTipText(c, q), q ? q[1] : null, false);
        });
        if (row.children.length > 6) tip.appendChild(el("div", { class: "row muted", text: translate("more_accounts", row.children.length - 6) }));
      } else {
        var kind = !p ? "" : p[5] ? "estimated_suffix" : p[2] === 1 ? "passive_sample" : "active_sample";
        tipRow(tip, row.name + (kind ? translate(kind) : ""), p ? p[1] : null, true);
      }
      paceRow(t);
      var near = (g.to - g.from) / g.plotW * 8;
      resets.forEach(function (r) { if (r >= g.from && Math.abs(r - t) <= near) tip.appendChild(el("div", { class: "note", text: fmtClock(unixDate(r)) + " " + translate("quota_reset") })); });
      tip.hidden = false;
      placeTip(tip, box, g, t, 6);
    });
  }

  // The value the detail line of row ends at: the latest reading (last), or
  // the estimate the line ends in (estimateLine, pooled), such as 100%
  // after a reset that no reading has come in for yet.
  function lineEnd(row) {
    var last = row.points[row.points.length - 1];
    return last && last[5] ? last[1] : row.last;
  }

  // A y-axis label of the detail chart, such as the low threshold, with at
  // most one decimal: "12.5%" fits the SIDE_GAP pixels left of the plot
  // beside the heading, which "12.345%" would cross into.
  function axisPercent(v) {
    return Math.round(v * 10) / 10 + "%";
  }

  // The detail chart's heading goes, as a column (.side), into the blank
  // left of the plot that lines the plot up with the overview; the plot
  // stays where it is. The y-axis labels keep the right SIDE_GAP pixels of
  // the blank. With stacked bands, or a heading taller than the chart,
  // the heading stays above the chart.
  var SIDE_GAP = 46;
  function placeDetailHead(wrap, head, box, g) {
    wrap.classList.remove("side");
    if (g.labelW < 190 || g.width !== box.clientWidth) return;
    wrap.style.setProperty("--detail-side", (g.labelW - SIDE_GAP) + "px");
    wrap.classList.add("side");
    if (head.offsetHeight > box.offsetHeight) wrap.classList.remove("side");
  }

  function hoverAt(e, root, rowId, source) {
    var rect = root.getBoundingClientRect();
    var t = chartGeom.t((e.clientX - rect.left) / rect.width * chartGeom.width);
    var touch = source === "detail" && e.pointerType === "touch";
    if (touch) t = Math.max(chartGeom.from, Math.min(chartGeom.to, t));
    else if (t < chartGeom.from || t > chartGeom.to) { setHover(null); return; }
    hoverSource = source;
    setHover(snapTime(t), rowId, touch);
  }

  // The nearest reading of the detail row (readingsOf), so the crosshair
  // and tooltip show a measured time. Where the row is estimated at the
  // pointer's time (rowAt; a total where every account is), only a
  // reading within half a sample step, SNAP_PX pixels and a quarter of
  // the estimated stretch (estimatedSpan) catches the pointer, so the
  // estimates in between can be pointed at, the middle half of a short
  // stretch too; elsewhere one within the gap limit does. Beyond that,
  // and after now, the pointer's own time is kept.
  function snapTime(t) {
    if (t > chartGeom.now) return t;
    var best = null, limit = gapLimit();
    snapPoints.forEach(function (p) {
      if (p[0] >= chartGeom.from && p[0] <= chartGeom.to && (best == null || Math.abs(p[0] - t) < Math.abs(best - t))) best = p[0];
    });
    var here = snapRow ? rowAt(snapRow, t, limit) : null, reach = limit;
    if (here && here[5] === 2) {
      reach = Math.min(sampleStep() / 2, SNAP_PX * (chartGeom.to - chartGeom.from) / chartGeom.plotW);
      reach = Math.min(reach, estimatedSpan(snapRow, t, limit, 4 * reach) / 4);
    }
    return best != null && Math.abs(best - t) <= reach ? best : t;
  }

  // The length of the stretch around t where row is estimated (rowAt, a
  // total where every account is): from point to point of the row, as
  // long as the row is estimated halfway between two points: between two
  // points it is measured or estimated throughout (lineAt). A stretch
  // longer than enough is not followed further. After the last point, the
  // stretch ends at t.
  function estimatedSpan(row, t, limit, enough) {
    var pts = row.points, lo = 0, hi = pts.length;
    while (lo < hi) {
      var mid = (lo + hi) >> 1;
      if (pts[mid][0] <= t) lo = mid + 1;
      else hi = mid;
    }
    function estimated(i) {
      var p = pts[i] && pts[i + 1] ? rowAt(row, (pts[i][0] + pts[i + 1][0]) / 2, limit) : null;
      return !!p && p[5] === 2;
    }
    var a = lo - 1, b = lo;
    if (a < 0) return 0;
    var start = pts[a][0], end = b < pts.length ? pts[b][0] : t;
    while (end - start < enough && estimated(a - 1)) start = pts[--a][0];
    while (end - start < enough && b < pts.length && estimated(b)) end = pts[++b][0];
    return end - start;
  }

  function setHover(t, rowId, touch) {
    touchReading = touch ? { t: t, row: rowId, window: historyWindow, range: historyRange } : null;
    hoverListeners.forEach(function (fn) { fn(t, rowId); });
  }

  // The table covers the requested range, without the sample before it,
  // and the readings only, not the estimated points of estimateLine.
  function renderChartTable(rows) {
    var table = $("chart-table");
    var from = new Date(history.from).getTime() / 1000;
    clear(table);
    rows.forEach(function (r) {
      (r.children || [r]).forEach(function (c) {
        var values = c.samples.filter(function (p) { return p[0] >= from; }).map(function (p) { return p[1]; });
        table.appendChild(el("tr", {}, [
          el("td", {}, maskedNodes(c.name)),
          el("td", { class: SENSITIVE, text: c.sub }),
          el("td", { class: "num", text: pct(c.last) }),
          el("td", { class: "num", text: pct(values.length ? Math.min.apply(null, values) : null) }),
          el("td", { class: "num", text: pct(values.length ? Math.max.apply(null, values) : null) }),
          el("td", { class: "num", text: String(values.length) }),
          el("td", { class: "num", text: c.inactive ? translate("inactive") : c.reset ? fmtCountdown(c.reset * 1000 - Date.now()) : "—" })
        ]));
      });
    });
  }

  // The level swatches of the legend, with the thresholds in use.
  function renderLegend() {
    var t = quotaThresholds();
    $("legend-full").textContent = translate("level_full") + " 100%";
    $("legend-high").textContent = translate("level_high") + " > " + t.notice + "%";
    $("legend-medium").textContent = translate("level_medium") + " " + t.low + "–" + t.notice + "%";
    $("legend-low").textContent = translate("level_low") + " ≤ " + t.low + "%";
    $("legend-empty").textContent = translate("level_empty") + " 0%";
  }

  // The chart is cleared and drawn again, and drawing it measures its width,
  // which lays the page out while the chart is empty. The card keeps its
  // height meanwhile, or the shorter page would pull the scroll position up.
  function renderChart() {
    if (!contentReady) return;
    renderLegend();
    // The chart measures its width, so a hidden chart is drawn when its view
    // shows.
    if ($("view-quota").hidden) return;
    var card = $("chart").parentNode;
    card.style.minHeight = card.offsetHeight + "px";
    try {
      drawChart();
    } finally {
      card.style.minHeight = "";
    }
  }

  function drawChart() {
    var overview = $("chart"), head = $("chart-detail-head"), detail = $("chart-detail");
    chartBehind = false;
    $("legend-estimated").hidden = true;
    $("legend-band").hidden = true;
    overview.classList.toggle("loading", historyLoading !== "" && historyLoading !== historyKey(historyWindow, historyRange));
    clear(overview); clear(head); clear(detail);
    clear($("chart-table"));
    var reading = touchReading;
    touchReading = null;
    hoverListeners = [];
    snapPoints = [];
    snapRow = null;
    $("chart-detail-wrap").hidden = true;
    if (!history || !status) {
      overview.appendChild(el("div", { class: "empty", text: historyFailed ? translate("history_failed", historyFailed) : translate("loading") }));
      return;
    }
    var rows = chartRows();
    if (!rows.length) {
      overview.appendChild(el("div", { class: "empty", text: translate("no_history") }));
      return;
    }
    if (!findRow(rows, chartSelected)) chartSelected = rows[0].id;
    var selected = findRow(rows, chartSelected);
    renderOverview(rows, overview, axisEnd(selected));
    $("chart-detail-wrap").hidden = false;
    renderDetail(selected, head, detail);
    placeDetailHead($("chart-detail-wrap"), head, detail, chartGeom);
    renderChartTable(rows);
    $("legend-projection").textContent = translate("legend_projection_" + historyWindow);
    // A touch reading can outlive its SVG. Rebuild it from the new data
    // at the same time, never from the old tooltip or its pixel position.
    if (reading && reading.row === selected.id && reading.window === historyWindow && reading.range === historyRange &&
        reading.t >= chartGeom.from && reading.t <= chartGeom.to) {
      hoverSource = "detail";
      setHover(reading.t, reading.row, true);
    }
  }

  // The buttons are rebuilt only when the window or the language changes;
  // otherwise the chosen range is marked in place, so the thumb stays on its
  // buttons. Clicks are handled by bindSegmented.
  function renderRangeButtons() {
    var box = $("range-buttons");
    var shown = chartWindow + " " + lang;
    if (box.getAttribute("data-shown") !== shown) {
      box.setAttribute("data-shown", shown);
      Array.prototype.forEach.call(box.querySelectorAll(".seg"), function (b) {
        thumbObserver.unobserve(b);
        box.removeChild(b);
      });
      RANGES[chartWindow].forEach(function (r) {
        box.appendChild(el("button", { type: "button", class: "seg", "data-value": r[0], text: translate("range_" + r[2], r[1]) }));
      });
      observeOptions(box);
    }
    pressSegment("range-buttons", range);
  }

  // With remember_chart_filters on, the chart filters are kept in this
  // browser's localStorage as {window, sort, ranges: {"5h": ..., "7d": ...}}
  // and restored when the page opens. Each window keeps its own range because
  // the two windows offer different ranges.
  // With remember_chart_expanded on, CHART_EXPANDED_STORE lists the
  // expanded totals by the id of their row without "group:", the provider
  // and the label, as in "claude|Claude"; one list serves both windows.
  // The switches read the settings form, so a change applies before it is
  // saved.
  var CHART_STORE = "lamplighter-chart-filters";
  var CHART_EXPANDED_STORE = "lamplighter-chart-expanded";

  function rememberChart() {
    var input = $("settings").elements["remember_chart_filters"];
    return !!(input && input.checked);
  }

  function rememberExpanded() {
    var input = $("settings").elements["remember_chart_expanded"];
    return !!(input && input.checked);
  }

  // The expanded groups. Groups the chart does not show, such as those of
  // the other window or of an account that is gone, stay in the list.
  function expandedGroups() {
    return Object.keys(chartExpanded).filter(function (id) {
      return chartExpanded[id] && id.indexOf("group:") === 0;
    }).map(function (id) { return id.slice(6); });
  }

  // The saved groups; a record that is not a list of names counts as none.
  function storedExpanded() {
    var saved = null;
    try { saved = JSON.parse(localStorage.getItem(CHART_EXPANDED_STORE) || "null"); } catch (err) {}
    if (!Array.isArray(saved)) return [];
    return saved.filter(function (name) { return typeof name === "string" && name; });
  }

  // Writes the saved groups, or deletes the record when there is none.
  function writeExpanded(names) {
    try {
      if (names.length) localStorage.setItem(CHART_EXPANDED_STORE, JSON.stringify(names));
      else localStorage.removeItem(CHART_EXPANDED_STORE);
    } catch (err) {}
  }

  // Adds or removes the group of row id in the saved list as the chart now
  // shows it. The list is read again first, so that the groups another tab
  // of this browser expanded or collapsed meanwhile are kept.
  function saveGroupExpanded(id) {
    if (!rememberExpanded() || id.indexOf("group:") !== 0) return;
    var name = id.slice(6);
    var names = storedExpanded().filter(function (n) { return n !== name; });
    if (chartExpanded[id]) names.push(name);
    writeExpanded(names);
  }

  // Adds the groups expanded now to the saved list, when the switch turns on.
  function saveChartExpanded() {
    if (!rememberExpanded()) return;
    var names = storedExpanded();
    expandedGroups().forEach(function (name) { if (names.indexOf(name) < 0) names.push(name); });
    writeExpanded(names);
  }

  // Expands the saved groups. Names without a row stay in the list until
  // the user collapses the group. With the switch off, as when it was
  // turned off in config.yaml or another browser, the record is deleted,
  // so that turning it on again does not bring back old groups.
  function restoreChartExpanded() {
    if (!rememberExpanded()) {
      writeExpanded([]);
      return;
    }
    storedExpanded().forEach(function (name) { chartExpanded["group:" + name] = true; });
  }

  function storedChartFilters() {
    try {
      var saved = JSON.parse(localStorage.getItem(CHART_STORE) || "null");
      if (saved && typeof saved === "object") return saved;
    } catch (err) {}
    return {};
  }

  function saveChartFilters() {
    if (!rememberChart()) return;
    var saved = storedChartFilters();
    var ranges = saved.ranges && typeof saved.ranges === "object" ? saved.ranges : {};
    ranges[chartWindow] = range;
    try {
      localStorage.setItem(CHART_STORE, JSON.stringify({ window: chartWindow, sort: chartSort, ranges: ranges }));
    } catch (err) {}
  }

  // Turning a chart switch on keeps the current state; turning it off
  // forgets it.
  function changeChartSwitch(input) {
    var expanded = input.name === "remember_chart_expanded";
    if (input.checked) {
      if (expanded) saveChartExpanded();
      else saveChartFilters();
    } else {
      try { localStorage.removeItem(expanded ? CHART_EXPANDED_STORE : CHART_STORE); } catch (err) {}
    }
  }

  // The remembered range of a window, or its default when nothing valid is saved.
  function rangeFor(kind) {
    var ranges = rememberChart() ? storedChartFilters().ranges : null;
    var saved = ranges && typeof ranges === "object" ? ranges[kind] : null;
    return RANGES[kind].some(function (r) { return r[0] === saved; }) ? saved : DEFAULT_RANGE[kind];
  }

  // Restores the chart state while the app is hidden (see preparePage). The
  // switches are set from the config first; one that is off deletes its
  // record, as turning it off on this page would. A saved window that no
  // account reports is offered while its history has samples in the range
  // (windowKinds), which is not loaded yet: its history is read first, for
  // LOAD_TIMEOUT at most, and the promise returned resolves once the window
  // is chosen. Returns null when nothing is to be read.
  function restoreChartState() {
    var effective = effectiveConfig(), form = $("settings").elements;
    ["remember_chart_filters", "remember_chart_expanded"].forEach(function (name) { fillInput(form[name], effective); });
    restoreChartExpanded();
    if (!rememberChart()) {
      try { localStorage.removeItem(CHART_STORE); } catch (err) {}
      return null;
    }
    var saved = storedChartFilters(), known = windowKinds().indexOf(saved.window) >= 0;
    if (known) chartWindow = saved.window;
    if (saved.sort === "default" || saved.sort === "low") chartSort = saved.sort;
    range = rangeFor(chartWindow);
    pressSegment("window-buttons", chartWindow);
    pressSegment("sort-buttons", chartSort);
    renderRangeButtons();
    if (known || !Object.prototype.hasOwnProperty.call(RANGES, saved.window)) return null;
    return fetchHistory(saved.window, rangeFor(saved.window), false, LOAD_TIMEOUT).catch(function () {}).then(function () {
      if (windowKinds().indexOf(saved.window) < 0) return;
      chartWindow = saved.window;
      range = rangeFor(chartWindow);
      renderWindowButtons();
      pressSegment("window-buttons", chartWindow);
      renderRangeButtons();
    });
  }

  // History responses by window and range. A chosen chart that is cached is
  // drawn at once and redrawn when the new response arrives. historyLoading
  // is the window and range being loaded for the chosen chart, and the chart
  // is grayed out while it differs from the one drawn. Each loadHistory call
  // draws only its own response, and only while it is the latest call.
  var historyCache = {};
  var historyPending = {};
  var historySeq = 0;
  var historyGen = 0;
  var historyTicket = 0;
  var historyRange = "";
  var historyLoading = "";
  var historyFailed = "";
  // A history request gives up after this long unless the caller sets
  // another limit, so one that hangs does not hold historyLoading, which
  // skips the refreshes of the chart (refreshHistory).
  var HISTORY_TIMEOUT = 30000;

  function historyKey(kind, name) { return kind + "|" + name; }

  // Requests a history, or joins the request for it that is under way unless
  // fresh is set; timeout is that of api, HISTORY_TIMEOUT when not given.
  // The cache keeps the response of the latest request, and the promise
  // resolves to it. A request sent before the cache was dropped
  // (noteGroups) resolves to its own response and leaves the cache as it
  // is.
  function fetchHistory(kind, name, fresh, timeout) {
    var key = historyKey(kind, name);
    if (historyPending[key] && !fresh) return historyPending[key].promise;
    var seq = ++historySeq, gen = historyGen;
    var entry = { seq: seq };
    var done = function () { if (historyPending[key] === entry) delete historyPending[key]; };
    entry.promise = api("GET", API + "/history?range=" + name + "&window=" + kind, undefined, timeout || HISTORY_TIMEOUT).then(function (data) {
      if (gen !== historyGen) return data;
      var cached = historyCache[key];
      if (!cached || cached.seq < seq) historyCache[key] = { seq: seq, data: data };
      done();
      return historyCache[key].data;
    }, function (err) {
      done();
      throw err;
    });
    historyPending[key] = entry;
    return entry.promise;
  }

  function showHistory(kind, name, data) {
    history = data;
    historyWindow = kind;
    historyRange = name;
    historyFailed = "";
    renderChart();
  }

  // Loads the chosen chart; fresh skips a request already under way, for
  // data that an action has just changed. Resolves to true when the chart
  // was drawn from the response.
  function loadHistory(fresh) {
    var kind = chartWindow, name = range, key = historyKey(kind, name), ticket = ++historyTicket;
    historyLoading = key;
    if (historyCache[key]) showHistory(kind, name, historyCache[key].data);
    else if (historyFailed) { historyFailed = ""; renderChart(); }
    else $("chart").classList.add("loading");
    return fetchHistory(kind, name, fresh).then(function (data) {
      if (ticket !== historyTicket) return false;
      historyLoading = "";
      showHistory(kind, name, data);
      return true;
    }).catch(function (err) {
      if (ticket !== historyTicket) return false;
      historyLoading = "";
      if (err.message !== "unauthorized") toast(translate("history_failed", err.message));
      // Without data of the chosen chart, the old chart gives way to the error.
      if (err.message !== "unauthorized" && historyKey(historyWindow, historyRange) !== key) {
        history = null;
        historyFailed = err.message;
      }
      renderChart();
      return false;
    });
  }

  // The status shows a reading the drawn chart lacks: an active query after
  // the last sample of its window, or a remaining that differs from it.
  // Passive readings that repeat the value are not written to the history,
  // so they do not count.
  function historyBehind() {
    var last = {};
    history.series.forEach(function (s) { if (s.points && s.points.length) last[s.group + "|" + s.window] = s.points[s.points.length - 1]; });
    var loaded = new Date(history.to).getTime() / 1000;
    // Without new readings the range still moves on, and an inactive
    // window hides once its last sample leaves it.
    if (Date.now() / 1000 - loaded > Math.max(300, sampleStep())) return true;
    return (status.accounts || []).some(function (a) {
      return (a.groups || []).some(function (g) {
        return (g.windows || []).some(function (w) {
          var seen = parseTime(w.observed_at);
          if (w.kind !== historyWindow || !seen) return false;
          var t = seen.getTime() / 1000, p = last[g.key + "|" + w.id];
          if (!p) return t > loaded;
          return t >= p[0] + 1 && (w.source === "active" || w.remaining !== p[1]);
        });
      });
    });
  }

  // Loads the drawn chart again when the status shows newer readings. While
  // the pointer is over the chart or a sample has the keyboard focus, a
  // redraw would replace the crosshair and tooltip, or the focused element,
  // so the new data waits until the pointer and the focus leave.
  var chartCard = $("chart").parentNode;
  var chartPointer = false;
  var chartBehind = false;

  function refreshHistory() {
    if (!history || !status || historyLoading || historyWindow !== chartWindow || historyRange !== range || !historyBehind()) return;
    var ticket = historyTicket;
    fetchHistory(historyWindow, historyRange, true).then(function (data) {
      if (ticket !== historyTicket || historyWindow !== chartWindow || historyRange !== range) return;
      history = data;
      if (chartPointer || chartCard.contains(document.activeElement)) chartBehind = true;
      else renderChart();
    }).catch(function () { /* tried again after the next status */ });
  }

  // After the first chart loads, the other window's chart is fetched so that
  // switching to it does not wait. Both kinds are fetched, since a kind no
  // account reports any more is offered while its history has samples in
  // the range.
  function prefetchHistory() {
    ["5h", "7d"].forEach(function (kind) {
      var name = rangeFor(kind);
      if (kind !== chartWindow && !historyCache[historyKey(kind, name)]) {
        fetchHistory(kind, name).then(function () { if (status && renderWindowButtons()) loadHistory(); }).catch(function () {});
      }
    });
  }

  // ---- Settings ----

  function getPath(obj, path) {
    return path.split(".").reduce(function (value, part) { return value && typeof value === "object" ? value[part] : undefined; }, obj);
  }

  function setPath(obj, path, value) {
    var parts = path.split(".");
    var target = obj;
    for (var i = 0; i < parts.length - 1; i++) {
      if (!target[parts[i]] || typeof target[parts[i]] !== "object") target[parts[i]] = {};
      target = target[parts[i]];
    }
    target[parts[parts.length - 1]] = value;
  }

  // Quota groups offered as ignition checkboxes: the provider's groups, the
  // groups seen on its accounts and any configured ones, in a stable order.
  function groupChoices(p, selected) {
    var names = p.groups.slice();
    (status.accounts || []).forEach(function (a) {
      if (a.provider !== p.id) return;
      (a.groups || []).forEach(function (g) { if (g.source_label && names.indexOf(g.source_label) < 0) names.push(g.source_label); });
    });
    (selected || []).forEach(function (name) { if (name && names.indexOf(name) < 0) names.push(name); });
    return names;
  }

  function renderGroupChecks(p, selected) {
    var box = document.querySelector("[data-groups='" + p.id + "']");
    if (!box) return;
    var existing = new Map();
    Array.prototype.forEach.call(box.querySelectorAll("[data-group]"), function (input) { existing.set(input.getAttribute("data-group"), input); });
    clear(box);
    groupChoices(p, selected).forEach(function (name) {
      var input = existing.get(name) || el("input", { type: "checkbox", "data-group": name });
      if (!input.settingsDirty && !input.hasAttribute("aria-invalid")) input.checked = (selected || []).some(function (s) { return s.toLowerCase() === name.toLowerCase(); });
      box.appendChild(el("label", { class: "inline" }, [input, document.createTextNode(name)]));
    });
  }

  function providersWithGroups() {
    return providerList().filter(function (p) { return p.groups && p.groups.length; });
  }

  // The edits of "Quota groups shown" not yet known to be applied, by
  // "<provider>|<source label>": {shown}, a new object for each edit. They
  // are what the page saves in hidden_groups; the checkboxes show them and
  // record changes in them, so a refill, or a checkbox made again after its
  // group left and came back, does not undo an edit still being saved.
  // refillSaved drops an edit once a save of it is applied.
  var shownEdits = {};

  // Quota groups offered under "Quota groups shown": the provider's groups,
  // the groups seen on its accounts, the hidden ones and those of
  // shownEdits, in a stable order. hidden lists hidden_groups.
  function shownGroupChoices(p, hidden) {
    var names = (p.groups || []).slice(), prefix = p.id + "|";
    (status.accounts || []).forEach(function (a) {
      if (a.provider !== p.id) return;
      (a.groups || []).forEach(function (g) { if (g.source_label && names.indexOf(g.source_label) < 0) names.push(g.source_label); });
    });
    (hidden || []).concat(Object.keys(shownEdits)).forEach(function (id) {
      if (typeof id === "string" && id.indexOf(prefix) === 0 && names.indexOf(id.slice(prefix.length)) < 0) names.push(id.slice(prefix.length));
    });
    return names;
  }

  // One checkbox per quota group of p, checked while the group shows, or
  // while its edit in shownEdits shows it, with the value
  // "<provider>|<source label>" of hidden_groups. A service with a single
  // group shows no checkboxes unless that group is hidden.
  function renderShownGroups(p, hidden) {
    var box = document.querySelector("[data-shown-groups='" + p.id + "']");
    if (!box) return;
    var list = box.querySelector(".checks"), existing = new Map(), anyHidden = false;
    Array.prototype.forEach.call(list.querySelectorAll("[data-shown-group]"), function (input) { existing.set(input.getAttribute("data-shown-group"), input); });
    clear(list);
    var names = shownGroupChoices(p, hidden);
    names.forEach(function (name) {
      var id = p.id + "|" + name;
      var input = existing.get(id) || el("input", { type: "checkbox", "data-shown-group": id });
      var edit = Object.prototype.hasOwnProperty.call(shownEdits, id) ? shownEdits[id] : null;
      input.checked = edit ? edit.shown : (hidden || []).indexOf(id) < 0;
      if (!input.checked) anyHidden = true;
      list.appendChild(el("label", { class: "inline" }, [input, document.createTextNode(name)]));
    });
    box.hidden = names.length < 2 && !anyHidden;
  }

  // Refills the checkboxes of renderShownGroups, except those of a service
  // where active, the focused element, is.
  function renderAllShownGroups(effective, active) {
    providerList().forEach(function (p) {
      var box = document.querySelector("[data-shown-groups='" + p.id + "']");
      if (!(box && active && box.contains(active))) renderShownGroups(p, effective.hidden_groups);
    });
  }

  // "+8" or "-3.5" for an offset in seconds.
  function utcOffset(seconds) {
    return (seconds >= 0 ? "+" : "-") + Math.abs(seconds / 3600);
  }

  function timezoneText() {
    var name = zoneSet(status) ? status.timezone : "", utc = "UTC" + utcOffset(offsetSeconds());
    var source = rawConfig.timezone || rawConfig.timezone_offset_hours !== undefined ? translate("tz_config") : translate("tz_cpa");
    return translate("tz_note", name ? name + " (" + utc + ")" : utc, source);
  }

  function topKey(name) { return name.split(".")[0]; }

  // Effective values come from the status config (defaults applied); saved
  // secrets come from the raw plugin config.
  function effectiveConfig() {
    var effective = JSON.parse(JSON.stringify(status.config || {}));
    effective.bark_url = rawConfig.bark_url || "";
    effective.models_api_key = rawConfig.models_api_key || "";
    var webhook = rawConfig.webhook || {};
    effective.webhook = effective.webhook || {};
    effective.webhook.url = webhook.url || "";
    effective.webhook.body = webhook.body || "";
    effective.webhook.headers = webhook.headers || {};
    // Plugins without MCP report neither field.
    if (effective.mcp_enabled === undefined) effective.mcp_enabled = !!rawConfig.mcp_enabled;
    if (!effective.mcp_listen) effective.mcp_listen = rawConfig.mcp_listen || MCP_LISTEN;
    return effective;
  }

  // Fields with data-format edit an object as text: "headers" as one
  // "Name: value" line per header, "json" as JSON, "hours" a list of
  // numbers as "24, 10".
  function formatValue(format, value) {
    if (format === "hours") return Array.isArray(value) ? value.join(", ") : "";
    if (!value || typeof value !== "object" || !Object.keys(value).length) return "";
    if (format === "headers") return Object.keys(value).map(function (name) { return name + ": " + value[name]; }).join("\n");
    return JSON.stringify(value);
  }

  // The lead times of the reset reminders, in hours, by window kind: the
  // range config.Parse keeps them in, and the message for a value outside it.
  var REMINDER_HOURS = {
    five_hour: { min: 0.5, max: 4.5, invalid: "hours_invalid_5h" },
    seven_day: { min: 1, max: 167, invalid: "hours_invalid_7d" }
  };
  var REMINDER_HOURS_MAX = 3;

  // The lead times in the text of an "hours" field, for the window kind
  // named by the last part of name: numbers separated by commas (English or
  // Chinese) or spaces, without duplicates, largest first. Throws with a
  // message for the field when the text is empty, holds anything but numbers
  // in range, or more than REMINDER_HOURS_MAX of them.
  function parseHours(text, name) {
    var range = REMINDER_HOURS[name.split(".").pop()];
    var parts = text.split(/[,，\s]+/).filter(Boolean);
    if (!parts.length) throw new Error(translate("hours_empty"));
    var hours = [];
    parts.forEach(function (part) {
      var value = /^(\d+(\.\d*)?|\.\d+)$/.test(part) ? Number(part) : NaN;
      if (!(value >= range.min && value <= range.max)) throw new Error(translate(range.invalid));
      if (hours.indexOf(value) < 0) hours.push(value);
    });
    if (hours.length > REMINDER_HOURS_MAX) throw new Error(translate("hours_too_many"));
    return hours.sort(function (a, b) { return b - a; });
  }

  // parseValue returns the object for the text of a data-format field named
  // name, null for empty text, or throws with a message for the field.
  function parseValue(format, text, name) {
    text = text.trim();
    if (format === "hours") return parseHours(text, name);
    if (!text) return null;
    if (format === "headers") {
      var headers = {};
      text.split(/\r?\n/).forEach(function (line) {
        if (!line.trim()) return;
        var at = line.indexOf(":");
        var name = at > 0 ? line.slice(0, at).trim() : "";
        if (!/^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/.test(name)) throw new Error(translate("headers_invalid"));
        headers[name] = line.slice(at + 1).trim();
      });
      return headers;
    }
    var value;
    try { value = JSON.parse(text); } catch (err) { throw new Error(translate("json_invalid")); }
    if (!value || typeof value !== "object" || Array.isArray(value)) throw new Error(translate("json_invalid"));
    return value;
  }

  function fillInput(input, effective) {
    var value = getPath(effective, input.name);
    var format = input.getAttribute("data-format");
    if (format) {
      input.value = formatValue(format, value);
      input.setCustomValidity("");
    } else if (input.type === "checkbox") input.checked = !!value;
    else if (input.type === "radio") input.checked = input.value === value;
    else input.value = value === undefined || value === null ? "" : value;
  }

  // keys, when given, limits the refill to those top-level keys and skips the
  // focused field, so a refill after a save leaves the field being edited alone.
  function fillSettings(keys) {
    var effective = effectiveConfig();
    var active = document.activeElement;
    Array.prototype.forEach.call($("settings").elements, function (input) {
      if (!input.name) return;
      if (keys && (!keys[topKey(input.name)] || input === active)) return;
      if (input.settingsDirty || input.hasAttribute("aria-invalid")) return;
      if (input.type === "radio" && saveControls(input).some(function (peer) { return peer.settingsDirty || peer.hasAttribute("aria-invalid"); })) return;
      fillInput(input, effective);
    });
    Array.prototype.forEach.call(document.querySelectorAll(".mode-switch"), function (box) { placeThumb(box, false); });
    providersWithGroups().forEach(function (p) {
      var box = document.querySelector("[data-groups='" + p.id + "']");
      if (!keys || (keys.providers && !(box && box.contains(active)))) {
        renderGroupChecks(p, getPath(effective, "providers." + p.id + ".groups"));
      }
    });
    if (!keys) renderAllShownGroups(effective, null);
    else if (keys.hidden_groups) renderAllShownGroups(effective, active);
    settingsFilled = true;
    $("timezone-note").textContent = timezoneText();
    renderIgnitionOff();
    renderIgnitionSlots();
    renderMcp();
  }

  // Segmented controls (.segmented button groups and .mode-switch radio
  // groups): a thumb sits under the selected option. Options differ in width,
  // so the thumb is measured to the option. bounce slides it there and plays
  // the squash animation; any other placement jumps without animating.
  // Code that changes the selection places the thumb itself; thumbObserver
  // places it again whenever a control or one of its options changes size,
  // such as after a language change, when the window is resized, and when a
  // hidden control (the page before the key is entered, the closed settings)
  // becomes visible.
  var thumbObserver = new ResizeObserver(function (entries) {
    entries.forEach(function (entry) {
      var box = entry.target.closest(".segmented, .mode-switch");
      if (box) placeThumb(box, false);
    });
  });

  function selectedOption(box) {
    if (box.classList.contains("mode-switch")) {
      var input = box.querySelector("input:checked");
      return input && input.closest(".mode-option");
    }
    return box.querySelector('.seg[aria-pressed="true"]:not([hidden])');
  }

  function placeThumb(box, bounce) {
    var thumb = box.querySelector(".seg-thumb");
    var option = selectedOption(box);
    if (!option) { thumb.hidden = true; return; }
    if (!option.offsetWidth) return; // not displayed; the observer places it once shown
    if (thumb.hidden) bounce = false; // nothing to slide from
    thumb.hidden = false;
    if (!bounce) thumb.style.transition = "none";
    // Fractional sizes, unlike offsetWidth, so the thumb fills grid columns
    // exactly. A pressed button is scaled around its center; the size is
    // taken without the scale.
    var rect = option.getBoundingClientRect(), outer = box.getBoundingClientRect();
    var scale = parseFloat(getComputedStyle(option).scale) || 1;
    var w = rect.width / scale, h = rect.height / scale;
    thumb.style.setProperty("--thumb-x", (rect.left + rect.width / 2 - w / 2 - outer.left - box.clientLeft) + "px");
    thumb.style.setProperty("--thumb-y", (rect.top + rect.height / 2 - h / 2 - outer.top - box.clientTop) + "px");
    thumb.style.setProperty("--thumb-w", w + "px");
    thumb.style.setProperty("--thumb-h", h + "px");
    if (bounce) thumb.classList.remove("bounce");
    void thumb.offsetWidth; // apply the jump before the transition returns, or restart the animation
    if (bounce) thumb.classList.add("bounce");
    else thumb.style.transition = "";
  }

  // Observes the options of a control; called again after they are rebuilt.
  function observeOptions(box) {
    Array.prototype.forEach.call(box.querySelectorAll(".seg, .mode-option"), function (option) {
      thumbObserver.observe(option);
    });
  }

  Array.prototype.forEach.call(document.querySelectorAll(".segmented, .mode-switch"), function (box) {
    // Dropping bounce once it has played keeps the squash from replaying
    // when the thumb is displayed again.
    var thumb = el("span", { class: "seg-thumb", "aria-hidden": "true", hidden: true });
    thumb.addEventListener("animationend", function () { thumb.classList.remove("bounce"); });
    box.insertBefore(thumb, box.firstChild);
    thumbObserver.observe(box);
    observeOptions(box);
  });
  Array.prototype.forEach.call(document.querySelectorAll(".mode-switch"), function (box) {
    box.addEventListener("change", function () { placeThumb(box, true); });
  });

  // The top-level config key a settings input belongs to.
  function inputTop(input) {
    if (input.hasAttribute && input.hasAttribute("data-group")) return "providers";
    if (input.hasAttribute && input.hasAttribute("data-shown-group")) return "hidden_groups";
    return input.name ? topKey(input.name) : "";
  }

  // The values of the inputs of some top-level keys as the user left them,
  // taken when the change is made. A save that waits in the queue builds its
  // patch from these, so a refill of the fields in the meantime does not
  // change what it saves.
  function captureIntent(tops) {
    var intent = { inputs: [], states: [], submitted: [] };
    // hidden_groups is saved from the edits, not from the checkboxes.
    if (tops.indexOf("hidden_groups") >= 0) intent.shown = Object.assign({}, shownEdits);
    Array.prototype.forEach.call($("settings").elements, function (input) {
      if (tops.indexOf(inputTop(input)) < 0) return;
      intent.inputs.push(input);
      intent.states.push({ value: input.value, checked: input.checked, valid: input.type !== "number" || input.checkValidity(), edit: input.settingsEdit || 0 });
    });
    return intent;
  }

  // The patch for one top-level key. CPA merges top-level keys only, so
  // objects are sent whole, starting from the saved object to keep keys the
  // page does not show. intent, from captureIntent, holds the values to
  // save; without it the inputs are read as they are now.
  function buildPatch(top, intent) {
    var patch = {};
    if (intent && !intent.submitted) intent.submitted = [];
    var base = rawConfig[top];
    var state = function (input) {
      var i = intent ? intent.inputs.indexOf(input) : -1;
      return i >= 0 ? intent.states[i] : { value: input.value, checked: input.checked, valid: input.type !== "number" || input.checkValidity() };
    };
    // Without a saved object, start from the effective one, so a field whose
    // text does not parse keeps the value the plugin uses.
    if ((top === "ignition" || top === "reset_reminder_hours") && !base) base = status.config && status.config[top];
    if (base && typeof base === "object") patch[top] = JSON.parse(JSON.stringify(base));
    // end_grace_minutes has no effect; a config of an older version can
    // still hold it.
    if (top === "ignition" && patch.ignition) delete patch.ignition.end_grace_minutes;
    Array.prototype.forEach.call($("settings").elements, function (input) {
      if (!input.name || topKey(input.name) !== top) return;
      var value, saved = state(input);
      var format = input.getAttribute("data-format");
      if (format) {
        // Text that does not parse keeps the saved value.
        try { value = parseValue(format, saved.value, input.name); } catch (err) { return; }
        if (value === null) {
          var parts = input.name.split(".");
          var parent = getPath(patch, parts.slice(0, -1).join("."));
          if (parent) delete parent[parts[parts.length - 1]];
          if (intent) intent.submitted.push(input);
          return;
        }
      } else if (input.type === "checkbox") value = saved.checked;
      else if (input.type === "radio") {
        if (!saved.checked) return;
        value = saved.value;
        if (intent) intent.inputs.forEach(function (peer) { if (peer !== input && peer.name === input.name) intent.submitted.push(peer); });
      } else if (input.type === "number") {
        // An empty or invalid field keeps the saved value, and its draft.
        if (saved.value === "" || !saved.valid) return;
        value = Number(saved.value);
      } else value = saved.value.trim();
      setPath(patch, input.name, value);
      if (intent) intent.submitted.push(input);
    });
    if (top === "providers") {
      if (!patch.providers) patch.providers = {};
      providerList().forEach(function (p) { if (!patch.providers[p.id]) patch.providers[p.id] = {}; });
      providersWithGroups().forEach(function (p) {
        patch.providers[p.id].groups = Array.prototype.filter.call(
          document.querySelectorAll("[data-groups='" + p.id + "'] [data-group]"), function (input) {
            if (intent) intent.submitted.push(input);
            return state(input).checked;
          }
        ).map(function (input) { return input.getAttribute("data-group"); });
      });
    }
    // hidden_groups is the saved list with the edits of shownEdits, as the
    // intent took them; other hidden groups stay, and an empty list deletes
    // the key. The saved list is read as the plugin reads it, so an edit
    // removes an entry written with spaces or twice. The checkboxes are not
    // read: one may have left the form, or been made again, meanwhile.
    if (top === "hidden_groups") {
      var hidden = hiddenList(base), edits = intent && intent.shown || shownEdits;
      Object.keys(edits).forEach(function (id) {
        var at = hidden.indexOf(id);
        if (edits[id].shown) { if (at >= 0) hidden.splice(at, 1); }
        else if (at < 0) hidden.push(id);
      });
      if (intent) intent.inputs.forEach(function (input) { if (input.hasAttribute && input.hasAttribute("data-shown-group")) intent.submitted.push(input); });
      patch[top] = hidden.length ? hidden : null;
    }
    // Turning MCP on without a key also saves a new key, since the plugin
    // does not listen without one.
    if (top === "mcp_enabled" && patch.mcp_enabled && !mcpKey().trim()) patch.mcp_key = newMcpKey();
    // Save the same URL and listen defaults that config.Parse applies, so
    // status comparisons do not wait on a trailing slash or an empty field.
    if (top === "bark_url" || top === "cpa_base_url") patch[top] = patch[top].replace(/\/+$/, "");
    if (top === "cpa_base_url" && !patch[top]) patch[top] = "http://127.0.0.1:8317";
    if (top === "mcp_listen" && !patch[top]) patch[top] = "127.0.0.1:8318";
    // A fixed offset from older versions is removed so the time zone follows CPA.
    if (rawConfig.timezone_offset_hours !== undefined) patch.timezone_offset_hours = null;
    // The single switches are replaced by recovery_notify and reset_reminder.
    if (top === "recovery_notify" && rawConfig.notify_recovery !== undefined) patch.notify_recovery = null;
    if (top === "reset_reminder" && rawConfig.notify_reset_reminders !== undefined) patch.notify_reset_reminders = null;
    return patch;
  }

  // Settings save serially. Each item owns its result and draft; section
  // headings and advanced legends summarize progress without hiding failures.
  var saveQueue = Promise.resolve();
  var saveSerial = 0;

  function saveHost(input) {
    var group = input.closest("fieldset") || input.closest(".settings-section");
    return group && group.querySelector(group.tagName === "FIELDSET" ? "legend" : ".card-title");
  }

  function saveControls(input) {
    var group = input.closest(".thresholds, .mode-switch");
    if (group) return Array.prototype.slice.call(group.querySelectorAll("input"));
    return /^(INPUT|SELECT|TEXTAREA|BUTTON)$/.test(input.tagName) ? [input] : [];
  }

  function saveItemKey(input) {
    var kind = input.getAttribute("data-account-field");
    if (kind) return input.closest(".account-setting").getAttribute("data-account") + ":" + kind;
    if (input.closest(".thresholds")) return "thresholds";
    if (input.hasAttribute("data-group")) return input.closest("[data-groups]").getAttribute("data-groups") + ":" + input.getAttribute("data-group");
    if (input.hasAttribute("data-shown-group")) return "shown:" + input.getAttribute("data-shown-group");
    return input.name || input.id;
  }

  function saveItemLabel(input) {
    if (input.id === "account-order-state") return translate("save_order");
    var kind = input.getAttribute("data-account-field");
    if (kind) return translate(kind === "name" ? "rename" : "weight");
    if (input.id === "mcp-key-new") return translate("mcp_key");
    if (input.closest(".thresholds")) return translate("thresholds");
    var mode = input.closest(".mode-switch");
    if (mode) return mode.getAttribute("aria-label");
    var service = input.getAttribute("data-service");
    if (service) return providerTitle(service) + " · " + translate(input.getAttribute("data-label") || "col_ignition_model", providerTitle(service));
    if (input.hasAttribute("data-group")) return providerTitle(input.closest("[data-groups]").getAttribute("data-groups")) + " · " + input.getAttribute("data-group");
    if (input.hasAttribute("data-shown-group")) {
      var shown = input.getAttribute("data-shown-group"), at = shown.indexOf("|");
      return providerTitle(shown.slice(0, at)) + " · " + shown.slice(at + 1);
    }
    var label = input.closest("label"), text = label && label.querySelector("span");
    return text ? text.textContent : input.getAttribute("aria-label") || input.name || input.id;
  }

  function saveEntry(host, input) {
    if (!host) return null;
    input = input || host;
    var key = saveItemKey(input);
    if (!host.saveEntries) host.saveEntries = new Map();
    var entry = host.saveEntries.get(key);
    if (!entry) {
      entry = { host: host };
      host.saveEntries.set(key, entry);
    }
    var old = entry.input;
    // Results outlive their DOM binding. Recreated account fields inherit
    // drafts and pending counts; queued completions use the current binding.
    if (old && old !== input && (old.accountDirty || old.accountPending || entry.failure) && input.hasAttribute("data-account-field")) {
      ["value", "accountSaved", "accountEdit", "accountDirty", "accountPending"].forEach(function (name) { input[name] = old[name]; });
    }
    entry.input = input;
    entry.controls = saveControls(input);
    entry.controls.forEach(function (control) {
      if (entry.failure) control.setAttribute("aria-invalid", "true");
      else control.removeAttribute("aria-invalid");
    });
    return entry;
  }

  // Re-render local status messages in the selected language; upstream text
  // and browser validation messages remain verbatim.
  function saveText(text) {
    var keys = ["save_saved", "save_saving", "save_waiting", "save_applied", "save_unconfirmed",
      "save_applied_verified", "save_applied_unverified", "mcp_error", "weight_invalid",
      "thresholds_order", "management_key_refused", "api_key_refused", "headers_invalid", "json_invalid",
      "hours_empty", "hours_too_many", "hours_invalid_5h", "hours_invalid_7d"];
    for (var i = 0; i < keys.length; i++) {
      var key = keys[i], languages = Object.keys(I18N);
      for (var j = 0; j < languages.length; j++) {
        var template = I18N[languages[j]][key], at = template.indexOf("{0}");
        if (at < 0 && text === template) return translate(key);
        if (at >= 0) {
          var before = template.slice(0, at), after = template.slice(at + 3);
          if (text.slice(0, before.length) === before && text.slice(text.length - after.length) === after) {
            return translate(key, text.slice(before.length, text.length - after.length));
          }
        }
      }
    }
    return text;
  }

  function renderSaveState(host) {
    if (!host || !host.saveEntries) return;
    var entries = Array.from(host.saveEntries.values()), failures = entries.filter(function (entry) { return entry.failure; });
    var latest = entries.filter(function (entry) { return entry.state; }).sort(function (a, b) { return b.order - a.order; })[0];
    failures.sort(function (a, b) { return b.failure.order - a.failure.order; });
    var failed = failures[0], state = failed ? "failed" : latest ? latest.state : "";
    var text = failed ? translate("save_field_failed", saveItemLabel(failed.input)) : latest ? saveText(latest.text) : "";
    // Items can share a control, which stays marked while any of them failed.
    var invalid = new Set();
    failures.forEach(function (entry) { entry.controls.forEach(function (control) { invalid.add(control); }); });
    entries.forEach(function (entry) {
      entry.controls.forEach(function (control) {
        if (invalid.has(control)) control.setAttribute("aria-invalid", "true");
        else control.removeAttribute("aria-invalid");
      });
    });
    var node = host.querySelector(".save-state");
    if (!node) { node = el("span", { class: "save-state", role: "status" }); host.appendChild(node); }
    node.setAttribute("data-state", state);
    clear(node);
    if (text) {
      if (failed) {
        var compact = el("span", { "data-save-part": "compact" });
        compact.textContent = translate("save_failed_compact");
        node.appendChild(compact);
      }
      var message = el("span", { "data-save-part": failed ? "summary" : "progress" });
      if (host.id === "account-order-state") maskedNodes(text).forEach(function (part) { message.appendChild(part); });
      else message.textContent = text;
      node.appendChild(message);
      if (failed) {
        var reason = el("span", { "data-save-part": "reason" });
        var detail = translate("save_failure_reason", saveText(failed.failure.text));
        if (host.id === "account-order-state") maskedNodes(detail).forEach(function (part) { reason.appendChild(part); });
        else reason.textContent = detail;
        node.appendChild(reason);
      }
      if (failures.length > 1) {
        var count = el("span", { "data-save-part": "count" });
        count.textContent = translate("save_more_failed", failures.length - 1);
        node.appendChild(count);
      }
    }
  }

  function renderSaveStates() {
    Array.prototype.forEach.call(document.querySelectorAll(".settings-section > .card-title, fieldset > legend"), renderSaveState);
  }

  function updateSaveEntry(entry, state, text) {
    entry.state = state;
    entry.text = text;
    if (state === "failed") entry.failure = { text: text, order: ++saveSerial };
    else if (state === "waiting" || state === "saved" || state === "verified" || state === "unverified") entry.failure = null;
    renderSaveState(entry.host);
  }

  function setSaveState(host, state, text, input) {
    var entry = saveEntry(host, input);
    if (!entry) return null;
    entry.owner = null;
    entry.order = ++saveSerial;
    updateSaveEntry(entry, state, text);
    return entry;
  }

  // Edits invalidate late replies without clearing an unresolved failure.
  function editSaveState(host, input) {
    var entry = saveEntry(host, input);
    if (!entry) return;
    entry.owner = null;
    if (!entry.failure) entry.state = "";
    renderSaveState(host);
  }

  var THRESHOLDS = ["notice_threshold", "low_threshold", "critical_threshold"];

  // The three thresholds must not increase from first to third. They save
  // together, so a value held back by the order saves once the order holds.
  function thresholdsInOrder() {
    var form = $("settings");
    var values = THRESHOLDS.map(function (name) { return form.elements[name].value === "" ? NaN : Number(form.elements[name].value); });
    return values.every(isFinite) && values[0] >= values[1] && values[1] >= values[2];
  }

  // The first threshold field the browser does not accept (min, max,
  // step), else null.
  function invalidThreshold() {
    var form = $("settings");
    return THRESHOLDS.map(function (name) { return form.elements[name]; }).filter(function (input) { return !input.checkValidity(); })[0] || null;
  }

  // Each control owns an edit generation, including changes made while a
  // different control of the same top-level key is awaiting confirmation.
  function noteEdit(input) {
    var controls = input.type === "radio" ? saveControls(input) : [input];
    controls.forEach(function (control) { control.settingsEdit = (control.settingsEdit || 0) + 1; });
  }

  // A save of hidden_groups carries every edit of shownEdits, so once it is
  // applied, an earlier failed save of another group's edit is done with:
  // the failure of that group leaves the heading, also when its checkbox
  // has left the form. An edit changed since the intent took it keeps its
  // own state.
  function settleShown(host, intent, input) {
    if (!host || !host.saveEntries) return;
    Object.keys(intent.shown).forEach(function (id) {
      var entry = host.saveEntries.get("shown:" + id);
      if (!entry || !entry.failure || entry.input === input || shownEdits[id] !== intent.shown[id]) return;
      entry.owner = null;
      updateSaveEntry(entry, "saved", translate("save_applied"));
    });
  }

  // Clear only drafts actually submitted by this save and unchanged since
  // its intent was captured. Independent failures remain owned by their item.
  function refillSaved(intent) {
    var keys = {}, any = false;
    if (intent.shown) {
      Object.keys(intent.shown).forEach(function (id) { if (shownEdits[id] === intent.shown[id]) delete shownEdits[id]; });
      keys.hidden_groups = any = true;
    }
    intent.submitted.forEach(function (input) {
      var saved = intent.states[intent.inputs.indexOf(input)];
      if (!saved || (input.settingsEdit || 0) !== saved.edit || input.hasAttribute("aria-invalid")) return;
      input.settingsDirty = false;
      keys[inputTop(input)] = true;
      any = true;
    });
    if (any) fillSettings(keys);
    if (keys.ignition) { renderIgnitionOff(); renderIgnitionSlots(); }
  }

  function saveField(event) {
    var input = event.target;
    var top = inputTop(input);
    if (!top) return;
    var host = saveHost(input);
    var tops = [top];
    // Browsers fill the password saved for this site, usually the management
    // key, into password fields. A value the browser fills in while the field
    // is not focused comes from autofill on page load; it is not saved, and
    // the field shows the saved value again. The management key is refused
    // with a message. Other new keys are checked against /v1/models before
    // saving; refusals retain the draft and inconclusive checks allow saving.
    var checked = Promise.resolve(null);
    if (input.type === "password") {
      var value = input.value.trim();
      if (autofilled(input) && document.activeElement !== input) {
        fillInput(input, effectiveConfig());
        return;
      }
      if (key && value === key) {
        setSaveState(host, "failed", translate("management_key_refused"), input);
        return;
      }
      if (value) checked = checkKey(value);
    }
    if (input.type === "number") {
      if (!input.checkValidity()) {
        setSaveState(host, "failed", input.validationMessage, input);
        input.reportValidity();
        return;
      }
      if (input.value === "") {
        // An emptied field shows the saved value again, which ends a
        // failure of its item. The thresholds save together, so a change
        // of another one that this field held back goes on below: it
        // saves, or the failure says what holds it back now.
        fillInput(input, effectiveConfig());
        input.settingsDirty = false;
        var entry = host && host.saveEntries && host.saveEntries.get(saveItemKey(input));
        var others = THRESHOLDS.indexOf(top) >= 0 &&
          THRESHOLDS.some(function (name) { return $("settings").elements[name].settingsDirty; });
        if (!others) {
          if (entry && entry.failure) {
            entry.owner = null;
            entry.failure = null;
            entry.state = "";
            renderSaveState(host);
          }
          return;
        }
      }
    }
    if (THRESHOLDS.indexOf(top) >= 0) {
      var invalid = invalidThreshold();
      if (invalid) { setSaveState(host, "failed", invalid.validationMessage, input); return; }
      if (!thresholdsInOrder()) { setSaveState(host, "failed", translate("thresholds_order"), input); return; }
      tops = THRESHOLDS;
    }
    var format = input.getAttribute("data-format");
    if (format) {
      try {
        parseValue(format, input.value, input.name);
        input.setCustomValidity("");
      } catch (err) {
        input.setCustomValidity(err.message);
        input.reportValidity();
        setSaveState(host, "failed", err.message, input);
        return;
      }
    }
    if (input.name === "ignition.enabled") renderIgnitionOff();
    if (top === "hidden_groups") shownEdits[input.getAttribute("data-shown-group")] = { shown: input.checked };
    var say = claimState(host, input);
    noteEdit(input);
    var intent = captureIntent(tops);
    saveQueue = saveQueue.then(function () { return checked; }).then(function (check) {
      // A key edited again during the check is checked by its own change event.
      if (input.type === "password" && input.value.trim() !== value) return;
      if (check && check.refused) {
        say("failed", translate("api_key_refused"));
        return;
      }
      var patch = {};
      tops.forEach(function (name) {
        var part = buildPatch(name, intent);
        Object.keys(part).forEach(function (k) { patch[k] = part[k]; });
      });
      return patchConfig(patch).then(function (token) {
        // Once applied, the fields show the values the plugin uses.
        showApplied(say, token, check, /^mcp_/.test(top)).then(function (applied) {
          if (!applied) return;
          if (intent.shown) settleShown(host, intent, input);
          refillSaved(intent);
        });
        return rereadConfig();
      }, function (err) {
        say("failed", err.message);
      });
    });
  }

  // checkKey asks CPA whether it accepts value as an API key for /v1/models,
  // the request the plugin makes with models_api_key. It resolves to ok when
  // CPA answers the request, refused on HTTP 401 and 403, and neither, with
  // the reason, when the check could not tell: then the key is saved anyway.
  function checkKey(value) {
    return fetch("/v1/models", { headers: { "Authorization": "Bearer " + value, "Accept": "application/json" } }).then(function (res) {
      if (res.status === 401 || res.status === 403) return { refused: true };
      if (res.ok) return { ok: true };
      return { reason: "HTTP " + res.status };
    }, function () { return { reason: translate("network_error") }; });
  }

  // ---- Applied config ----

  // Every config write of the page carries a new config_token. The plugin
  // reports, as config_applied_token in the status, the token of the config
  // it has applied, MCP included. A save counts as applied when that token
  // is its own or one this page saved after it, since a later config
  // contains the earlier change. savedTokens lists the tokens of this
  // page's saves, oldest first.
  var savedTokens = [];
  // Saves still waiting to be applied: {token, since, done}.
  var applyWaits = [];
  var applyTimer = null;
  var APPLY_TIMEOUT = 15000;

  // 16 random hexadecimal digits.
  function newConfigToken() {
    var bytes = new Uint8Array(8);
    crypto.getRandomValues(bytes);
    var text = "";
    for (var i = 0; i < bytes.length; i++) text += (bytes[i] < 16 ? "0" : "") + bytes[i].toString(16);
    return text;
  }

  // Whether the applied token covers the save with token: it is that save
  // or a later one of this page.
  function tokenApplied(tokens, token, applied) {
    var saved = tokens.indexOf(token);
    return saved >= 0 && !!applied && tokens.indexOf(applied) >= saved;
  }

  // Writes a patch of the plugin config with a new token, and resolves to
  // the token once CPA has saved it. Before it resolves, rawConfig takes
  // the patched keys, a null value deleting its key, so a field refilled
  // after the save shows what was saved.
  function patchConfig(patch) {
    var token = newConfigToken(), body = {};
    Object.keys(patch).forEach(function (name) { body[name] = patch[name]; });
    body.config_token = token;
    return api("PATCH", CONFIG_API, body).then(function () {
      Object.keys(patch).forEach(function (name) {
        if (patch[name] === undefined || patch[name] === null) delete rawConfig[name];
        else rawConfig[name] = patch[name];
      });
      if (pendingOrder) rawConfig.account_order = pendingOrder.slice();
      savedTokens.push(token);
      if (savedTokens.length > 200) savedTokens.shift();
      return token;
    });
  }

  function lastToken() { return savedTokens.length ? savedTokens[savedTokens.length - 1] : ""; }

  // Resolves to true once the plugin has applied the save with token, or
  // to false at APPLY_TIMEOUT. The deadline is a timer of its own, so a
  // status request that hangs does not delay it, and a status that reports
  // the token after it no longer counts. The status is read every second
  // while a save waits.
  function whenApplied(token) {
    if (tokenApplied(savedTokens, token, status && status.config_applied_token)) return Promise.resolve(true);
    return new Promise(function (resolve) {
      var wait = { token: token };
      wait.done = function (applied) {
        clearTimeout(wait.timer);
        applyWaits = applyWaits.filter(function (w) { return w !== wait; });
        resolve(applied);
      };
      wait.timer = setTimeout(function () { wait.done(false); }, APPLY_TIMEOUT);
      applyWaits.push(wait);
      pollApplied();
    });
  }

  // Settles the waiting saves that the status shows as applied. Called with
  // every status.
  function checkApplied() {
    var applied = status && status.config_applied_token;
    applyWaits.slice().forEach(function (w) {
      if (tokenApplied(savedTokens, w.token, applied)) w.done(true);
    });
  }

  // A status request of the poll gives up after this long, so the next one
  // can start.
  var POLL_TIMEOUT = 4000;

  function pollApplied() {
    if (applyTimer || !applyWaits.length) return;
    applyTimer = setTimeout(function () {
      loadStatus(POLL_TIMEOUT, true).catch(function () {}).then(function () {
        applyTimer = null;
        checkApplied();
        pollApplied();
      });
    }, 1000);
  }

  // Ownership is per item, so a late reply cannot label a newer edit and a
  // different item's success cannot clear this item's failure.
  function claimState(host, input) {
    var entry = setSaveState(host, "saving", translate("save_saving"), input), owner = {};
    if (entry) entry.owner = owner;
    return function (state, text) {
      if (!entry || entry.owner !== owner) return false;
      updateSaveEntry(entry, state, text);
      return true;
    };
  }

  // The save state of a field after CPA saved it, through say from
  // claimState: waiting until the plugin applies it, then applied, or
  // unconfirmed after the timeout. A change of MCP settings shows the MCP
  // error instead when the endpoint does not start. check is the result of
  // checkKey for an API key. The save waits for its token even when a newer
  // save owns the field's state.
  function showApplied(say, token, check, mcp) {
    say("waiting", translate("save_waiting"));
    return whenApplied(token).then(function (applied) {
      var error = mcp && status && status.mcp && status.mcp.enabled && status.mcp.error;
      if (!applied) say("unverified", translate("save_unconfirmed"));
      else if (error) say("failed", translate("mcp_error", error));
      else if (check && check.ok) say("verified", translate("save_applied_verified"));
      else if (check) say("unverified", translate("save_applied_unverified", check.reason));
      else say("saved", translate("save_applied"));
      return applied;
    });
  }

  // ---- Ignition and MCP settings ----

  // With ignition off, its settings stay editable but are grayed out, with
  // a note that they do not apply.
  function renderIgnitionOff() {
    var input = $("settings").elements["ignition.enabled"];
    var off = !(input && input.checked);
    $("ignition-params").classList.toggle("off", off);
    $("ignition-off").hidden = !off;
  }

  var MCP_LISTEN = "127.0.0.1:8318";
  var MCP_URL_STORE = "lamplighter-mcp-url";
  var mcpKeyShown = false;

  // 32 random bytes in base64url after the llmcp_ prefix.
  function newMcpKey() {
    var bytes = new Uint8Array(32);
    crypto.getRandomValues(bytes);
    var text = "";
    for (var i = 0; i < bytes.length; i++) text += String.fromCharCode(bytes[i]);
    return "llmcp_" + btoa(text).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
  }

  function mcpKey() { return typeof rawConfig.mcp_key === "string" ? rawConfig.mcp_key : ""; }

  function maskedKey(value) { return value ? value.slice(0, 6) + "••••••••••••" + value.slice(-4) : ""; }

  // The public address as clients use it: https:// in front of an address
  // without a scheme. "" when value is empty, null when it is not an http or
  // https address. The host is ASCII letters, digits and "-" in parts joined
  // by ".", without bracketed IPv6 addresses; the path is printable ASCII
  // without "#", "?" and "\", and the port at most 65535. The ends are
  // trimmed of Unicode white space. internal/web/testdata/public_urls.json
  // lists the cases.
  var PUBLIC_URL_TRIM = /^[\t\n\v\f\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]+|[\t\n\v\f\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]+$/g;
  var PUBLIC_URL_FORM = /^[Hh][Tt][Tt][Pp][Ss]?:\/\/[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*(?::([0-9]{1,5}))?(\/[\x21\x22\x24-\x3e\x40-\x5b\x5d-\x7e]*)?$/;
  function publicUrl(value) {
    var text = String(value || "").replace(PUBLIC_URL_TRIM, "");
    if (!text) return "";
    var full = /^[A-Za-z][A-Za-z0-9+.-]*:\/\//.test(text) ? text : "https://" + text;
    var m = PUBLIC_URL_FORM.exec(full);
    return m && !(m[1] && Number(m[1]) > 65535) ? full : null;
  }

  // The public address kept in this browser, trimmed as publicUrl trims
  // it. Another tab may have changed it since this one filled its field, so
  // the configs read it here; the field serves only where localStorage is
  // not available.
  function storedPublicUrl() {
    try { return localStorage.getItem(MCP_URL_STORE) || ""; } catch (err) {}
    var field = $("mcp-public-url");
    return field ? field.value.replace(PUBLIC_URL_TRIM, "") : "";
  }

  // Shows the public address another tab saved (a storage event with key,
  // null when the storage was cleared) in the field and the configs.
  function syncPublicUrl(key) {
    if (key !== MCP_URL_STORE && key !== null) return;
    $("mcp-public-url").value = storedPublicUrl();
    renderMcp();
  }

  // Keeps the public address typed in the field, or deletes it when empty.
  function savePublicUrl(value) {
    var text = String(value || "").replace(PUBLIC_URL_TRIM, "");
    try {
      if (text) localStorage.setItem(MCP_URL_STORE, text);
      else localStorage.removeItem(MCP_URL_STORE);
    } catch (err) {}
  }

  // The address clients use, without the path /mcp: the public address
  // kept in this browser while it is valid, with /mcp and trailing slashes
  // taken off its path, or http:// and the listen address. A listen address
  // without a host or on all interfaces is reached through the host of this
  // page.
  function mcpBaseUrl() {
    var stored = publicUrl(storedPublicUrl());
    if (stored) {
      var path = PUBLIC_URL_FORM.exec(stored)[2] || "";
      return stored.slice(0, stored.length - path.length) + path.replace(/\/+$/, "").replace(/\/mcp$/, "");
    }
    var input = $("settings").elements["mcp_listen"];
    var listen = (input && input.value.trim()) || (status && status.mcp && status.mcp.listen) || MCP_LISTEN;
    var at = listen.lastIndexOf(":");
    var host = at >= 0 ? listen.slice(0, at) : listen, port = at >= 0 ? listen.slice(at) : "";
    if (!host || host === "0.0.0.0" || host === "[::]" || host === "::") host = location.hostname || "127.0.0.1";
    return "http://" + host + port;
  }

  // A POSIX shell word for text: single quotes, with ' written as '\''.
  function shellQuote(text) {
    return "'" + String(text).replace(/'/g, "'\\''") + "'";
  }

  // The commands quote the address and the header for the shell; the JSON
  // is built by JSON.stringify.
  function mcpSnippets(url, secret) {
    var auth = shellQuote("Authorization: Bearer " + secret);
    return [
      ["mcp_claude", "claude mcp add --transport http lamplighter " + shellQuote(url) + " --header " + auth],
      ["mcp_json", JSON.stringify({ mcpServers: { lamplighter: { type: "http", url: url, headers: { Authorization: "Bearer " + secret } } } }, null, 2)],
      ["mcp_stdio", "npx mcp-remote " + shellQuote(url) + " --header " + auth]
    ];
  }

  // The key, the state the plugin reports and the client configs. The
  // configs show the key masked until it is shown; copying copies it whole.
  function renderMcp() {
    if (!$("mcp-key-view")) return;
    var secret = mcpKey();
    var view = $("mcp-key-view");
    view.textContent = secret ? (mcpKeyShown ? secret : maskedKey(secret)) : translate("mcp_key_unset");
    view.classList.toggle("muted", !secret);
    $("mcp-key-show").hidden = !secret;
    $("mcp-key-show").textContent = translate(mcpKeyShown ? "mcp_hide" : "mcp_show");
    $("mcp-key-copy").hidden = !secret;

    var box = $("mcp-status");
    clear(box);
    var mcp = status && status.mcp;
    if (!mcp) box.appendChild(badge("muted", translate("mcp_unknown")));
    else if (mcp.running) {
      box.appendChild(badge("success", translate("mcp_running")));
      box.appendChild(el("span", { class: "mono", text: (mcp.listen || "") + (mcp.path || "/mcp") }));
    } else {
      box.appendChild(badge(mcp.enabled && mcp.error ? "failure" : "muted", translate("mcp_stopped")));
      if (mcp.error) box.appendChild(el("span", { class: "error-text", text: mcp.error }));
    }

    var publicField = $("mcp-public-url");
    var invalid = publicUrl(storedPublicUrl()) === null;
    $("mcp-public-url-error").hidden = !invalid;
    if (invalid) publicField.setAttribute("aria-invalid", "true");
    else publicField.removeAttribute("aria-invalid");
    var url = mcpBaseUrl() + "/mcp";
    var snippets = $("mcp-snippets");
    clear(snippets);
    var shown = secret ? (mcpKeyShown ? secret : maskedKey(secret)) : "<key>";
    var full = mcpSnippets(url, secret || "<key>");
    mcpSnippets(url, shown).forEach(function (s, i) {
      var copy = el("button", { type: "button", class: "btn btn-ghost btn-sm", text: translate("copy"), onclick: function () { copyText(full[i][1], copy); } });
      snippets.appendChild(el("div", { class: "snippet" }, [
        el("div", { class: "snippet-head" }, [el("span", { class: "field-label", text: translate(s[0]) }), copy]),
        el("pre", { class: "mono" }, [el("code", { text: s[1] })])
      ]));
    });
    if (!secret) snippets.appendChild(el("p", { class: "hint", text: translate("mcp_no_key") }));
  }

  // Copies text, through a selected text area where the Clipboard API is
  // not available, as in an iframe without the permission.
  function copyText(text, button) {
    var done = function () { toast(translate("copied")); };
    var fallback = function () {
      var area = el("textarea", { class: "copy-buffer", readonly: true });
      area.value = text;
      document.body.appendChild(area);
      area.select();
      var ok = false;
      try { ok = document.execCommand("copy"); } catch (err) {}
      document.body.removeChild(area);
      if (ok) done(); else toast(translate("copy_failed"));
    };
    if (navigator.clipboard && navigator.clipboard.writeText) navigator.clipboard.writeText(text).then(done, fallback);
    else fallback();
  }

  // A new key replaces the old one at once; replacing a key asks first.
  function generateMcpKey() {
    if (mcpKey() && !confirm(translate("mcp_regenerate_confirm"))) return;
    var button = $("mcp-key-new"), say = claimState(saveHost(button), button), secret = newMcpKey();
    saveQueue = saveQueue.then(function () {
      return patchConfig({ mcp_key: secret }).then(function (token) {
        showApplied(say, token, null, true);
        return rereadConfig();
      }, function (err) {
        say("failed", err.message);
      });
    });
  }

  // autofilled reports whether the browser filled in the value. Firefox and
  // recent Chrome know :autofill; Safari and older Chrome only the prefixed
  // name.
  function autofilled(input) {
    try { if (input.matches(":autofill")) return true; } catch (err) {}
    try { return input.matches(":-webkit-autofill"); } catch (err) { return false; }
  }

  // One line per channel; a webhook also shows the start of its response and,
  // without a success condition, that only the HTTP status was checked.
  function renderTestResults(results) {
    var box = $("test-results");
    clear(box);
    (results || []).forEach(function (r) {
      var children = [el("span", { text: r.ok ? translate("test_ok", r.channel) : translate("test_failed", r.channel, r.error) })];
      if (r.ok && r.response) children.push(el("span", { class: "hint", text: translate("test_response", r.response) }));
      if (r.ok && r.unchecked) children.push(el("span", { class: "hint", text: translate("test_unchecked") }));
      box.appendChild(el("div", { class: "test-result " + (r.ok ? "ok" : "failed") }, children));
    });
  }

  // Resolves to the config read, which must be an object: an answer that
  // is not, such as the page of a proxy, fails like a request.
  function fetchConfig(timeout, signal) {
    return api("GET", CONFIG_API, undefined, timeout, signal).then(function (data) {
      if (Array.isArray(data)) throw new Error(translate("bad_response"));
      return data;
    });
  }

  function useConfig(data) {
    rawConfig = data;
    if (pendingOrder) rawConfig.account_order = pendingOrder.slice();
    renderMcp();
  }

  function loadConfig(timeout) {
    return fetchConfig(timeout).then(function (data) {
      useConfig(data);
      return data;
    });
  }

  // Reads the config again after a save. The save stands when this read
  // fails: rawConfig already holds what was saved (see patchConfig), and
  // the next read catches up.
  function rereadConfig() {
    return loadConfig().catch(function () {});
  }

  // Opening the page also checks for a newer release, after the first status
  // so that this status does not replace the result. The plugin reads GitHub
  // at most once a minute; failures stay silent like the periodic check.
  function checkUpdate() {
    api("POST", API + "/check-update", {}).then(function (data) {
      if (data.status) useStatus(data.status);
    }).catch(function () {});
  }

  // ---- Startup ----

  // The app shows once the status and a valid config have arrived and the
  // chart state is restored (contentReady); until then a card says the page
  // is loading or why it failed, with a button to try again. The card shows
  // only after LOAD_CARD_DELAY, so a quick start does not flash it. Once a
  // load has its answers, the page takes them (pagePrepared), and a request
  // that asks for the management key afterwards reloads the page (askForKey).
  var contentReady = false;
  var pagePrepared = false;
  // The load under way: {cancel, promise}; see loadPage.
  var pageLoad = null;
  var loadState = { state: "", message: "" };
  var loadCardTimer = null;
  var LOAD_TIMEOUT = 15000;
  var LOAD_CARD_DELAY = 300;

  function hideContent() {
    contentReady = false;
    $("app").hidden = true;
  }

  function showContent() {
    contentReady = true;
    setLoadState("");
    $("app").hidden = false;
  }

  // state is "loading", "failed" with the reason in message, or "".
  function setLoadState(state, message) {
    loadState = { state: state, message: message || "" };
    clearTimeout(loadCardTimer);
    if (state === "loading" && $("load-section").hidden) loadCardTimer = setTimeout(renderLoadCard, LOAD_CARD_DELAY);
    else renderLoadCard();
  }

  function renderLoadCard() {
    $("load-section").hidden = !loadState.state;
    $("load-text").textContent = loadState.state === "failed" ? translate("load_failed", loadState.message) : translate("loading");
    $("load-retry").hidden = loadState.state !== "failed";
  }

  function keyAsked() { return !$("key-section").hidden; }

  // Cancels the load under way; it then ends without changing the page.
  function cancelLoad() {
    if (pageLoad) pageLoad.cancel();
    pageLoad = null;
  }

  // Starts with the key entered in this tab, or the one the Management
  // Center remembers; without one, asks for it. A key a header cannot carry
  // is asked for again at once, since the browser would fail its requests
  // without a 401.
  function begin() {
    try { key = sessionStorage.getItem(KEY_STORE) || ""; } catch (err) {}
    key = key || centerKey();
    if (!key) askForKey("");
    else if (!validKey(key)) askForKey(translate("key_invalid"));
    else start();
  }

  function start() {
    $("key-section").hidden = true;
    loadPage();
    clearInterval(refreshTimer);
    refreshTimer = setInterval(function () {
      if (document.hidden || keyAsked()) return;
      if (!contentReady) loadPage();
      else loadStatus().then(refreshHistory).catch(function () {});
    }, 30000);
  }

  // Reads the status and the config, restores the page state from them
  // while the app is still hidden (preparePage), then shows the page
  // (showPage). One load runs at a time: it holds pageLoad until it ends.
  // Each request gives up after LOAD_TIMEOUT, and the first failure cancels
  // the other. A load that asks for the management key before it has its
  // answers is cancelled (cancelLoad) and ends without changing the page.
  // Resolves to whether the page was shown.
  function loadPage() {
    if (pageLoad) return pageLoad.promise;
    var abort = window.AbortController ? new AbortController() : null;
    var round = { failure: null, answers: [] };
    var current = function () { return pageLoad === round; };
    round.cancel = function () { if (abort) abort.abort(); };
    pageLoad = round;
    setLoadState("loading");
    var request = function (read, at) {
      return read(LOAD_TIMEOUT, abort ? abort.signal : undefined).then(function (data) {
        round.answers[at] = data;
      }, function (err) {
        if (round.failure) return;
        round.failure = err;
        round.cancel();
      });
    };
    round.promise = Promise.all([request(fetchStatus, 0), request(fetchConfig, 1)]).then(function () {
      if (!current()) return false;
      if (round.failure) {
        pageLoad = null;
        setLoadState("failed", round.failure.message);
        return false;
      }
      return preparePage(round.answers[0], round.answers[1]).then(function () {
        if (!current()) return false;
        pageLoad = null;
        showPage();
        return true;
      });
    });
    return round.promise;
  }

  // Takes the status and the config cfg of a load and restores the chart
  // state while the app is hidden, with the history of a saved window it may
  // need, before the first chart and before anything can be clicked.
  // Resolves once the chart state is restored.
  function preparePage(data, cfg) {
    pagePrepared = true;
    useStatus(data);
    useConfig(cfg);
    return Promise.resolve(restoreChartState());
  }

  // Shows the page, then loads the chosen chart.
  function showPage() {
    checkUpdate();
    // Shown before drawing, since the chart measures its width; nothing
    // is painted before the drawing below.
    showContent();
    renderStatus();
    fillSettings();
    loadHistory().then(function (loaded) {
      if (loaded) prefetchHistory();
    });
  }

  // The key is kept for this tab and the page loads anew with it. Without
  // sessionStorage the page loads with the key, which lasts until the page
  // reloads: the key form shows only on a page that has taken nothing (see
  // askForKey). A key a header cannot carry is not taken.
  function submitKey(e) {
    e.preventDefault();
    var entered = $("key-input").value.trim();
    if (!entered) return;
    if (!validKey(entered)) {
      $("key-error").hidden = false;
      $("key-error").textContent = translate("key_format");
      return;
    }
    try {
      sessionStorage.setItem(KEY_STORE, entered);
      location.reload();
      return;
    } catch (err) {}
    key = entered;
    start();
  }
  $("key-form").addEventListener("submit", submitKey);
  $("refresh-all").addEventListener("click", function (e) {
    runAction(e.currentTarget, API + "/refresh", {}, translate("refreshed_all"));
  });
  $("test-notify").addEventListener("click", function (e) {
    // The test waits for the saves under way and for the plugin to apply
    // the latest of them. When it is not applied in time, the test is not
    // sent, since it would use the settings before the change.
    var button = e.currentTarget;
    button.disabled = true;
    var results = $("test-results");
    clear(results);
    saveQueue.then(function () {
      var token = lastToken();
      if (!token || tokenApplied(savedTokens, token, status && status.config_applied_token)) return true;
      results.appendChild(el("div", { class: "test-result hint", text: translate("test_waiting") }));
      return whenApplied(token);
    }).then(function (applied) {
      if (!applied) {
        clear(results);
        results.appendChild(el("div", { class: "test-result failed", text: translate("test_not_applied") }));
        return null;
      }
      return api("POST", API + "/test-notify", {});
    }).then(function (data) {
      if (!data) return;
      if (data.status) useStatus(data.status);
      renderTestResults(data.results);
      if (data.ok) toast(translate("test_sent"));
      else if (!data.results) toast(translate("failed", data.error));
      else toast(translate(data.results.some(function (r) { return r.ok; }) ? "test_some_failed" : "test_all_failed"));
    }).catch(function (err) {
      clear(results);
      if (err.message !== "unauthorized") toast(translate("failed", err.message));
    }).then(function () { button.disabled = false; });
  });
  $("settings").addEventListener("change", saveField);
  // Keep failed drafts visible while invalidating responses for older edits.
  $("settings").addEventListener("input", function (e) {
    var accountField = e.target.hasAttribute("data-account-field");
    if (accountField) {
      e.target.accountDirty = true;
      e.target.accountEdit = (e.target.accountEdit || 0) + 1;
    } else e.target.settingsDirty = true;
    var top = inputTop(e.target);
    if (top) noteEdit(e.target);
    var host = accountField ? accountFieldHost(e.target) : top ? saveHost(e.target) : null;
    if (host) editSaveState(host, e.target);
    if (e.target.name === "mcp_listen") renderMcp();
    if (e.target.name === "ignition.start_hour" || e.target.name === "ignition.end_hour") renderIgnitionSlots();
  });
  $("mask-toggle").addEventListener("click", toggleMask);
  $("mcp-key-new").addEventListener("click", generateMcpKey);
  $("mcp-key-show").addEventListener("click", function () { mcpKeyShown = !mcpKeyShown; renderMcp(); });
  $("mcp-key-copy").addEventListener("click", function (e) { copyText(mcpKey(), e.currentTarget); });
  // The public address stays in this browser; the configs follow it, also
  // when another tab changes it.
  $("mcp-public-url").addEventListener("input", function (e) {
    savePublicUrl(e.target.value);
    renderMcp();
  });
  try { $("mcp-public-url").value = localStorage.getItem(MCP_URL_STORE) || ""; } catch (err) {}

  // The quota and settings views; the last one shown is kept in this
  // browser. The chart is drawn when its view shows, since it measures its
  // width.
  var VIEW_STORE = "lamplighter-view";
  function showView(name, bounce) {
    var settings = name === "settings";
    $("view-quota").hidden = settings;
    $("view-settings").hidden = !settings;
    pressSegment("view-buttons", settings ? "settings" : "quota", bounce);
    try { localStorage.setItem(VIEW_STORE, settings ? "settings" : "quota"); } catch (err) {}
    if (!settings && history && status) renderChart();
    if (!settings && contentReady) updateResets();
  }
  $("view-buttons").addEventListener("click", function (e) {
    var button = e.target.closest(".seg");
    if (button && button.getAttribute("aria-pressed") !== "true") showView(button.getAttribute("data-value"), true);
  });
  $("settings").elements["remember_chart_filters"].addEventListener("change", function (e) { changeChartSwitch(e.target); });
  $("settings").elements["remember_chart_expanded"].addEventListener("change", function (e) { changeChartSwitch(e.target); });
  $("load-retry").addEventListener("click", function () { loadPage(); });
  $("settings").addEventListener("submit", function (e) { e.preventDefault(); });
  // Enter commits a text or number field; leaving it fires the change that saves it.
  $("settings").addEventListener("keydown", function (e) {
    if (e.key === "Enter" && e.target.tagName === "INPUT" && /^(text|number|password)$/.test(e.target.type)) {
      e.preventDefault();
      e.target.blur();
    }
  });
  $("reset-filter").addEventListener("click", function (e) {
    var button = e.target.closest(".seg");
    if (!button || button.getAttribute("aria-pressed") === "true") return;
    resetFilter = button.getAttribute("data-value");
    pressSegment("reset-filter", resetFilter, true);
    resetLimit = 5;
    updateResets();
  });
  $("reset-more").addEventListener("click", function () {
    if (this.getAttribute("aria-disabled") === "true") return;
    resetLimit += 10;
    updateResets();
  });
  $("reset-collapse").addEventListener("click", function () { resetLimit = 5; updateResets(); });
  document.addEventListener("visibilitychange", updateResets);
  $("events-more").addEventListener("click", function () { eventsExpanded = !eventsExpanded; renderEvents(); });
  $("events-5h").addEventListener("change", function (e) {
    showFiveHourResets = e.target.checked;
    try { localStorage.setItem(EVENTS_STORE, showFiveHourResets ? "1" : "0"); } catch (err) {}
    if (status && contentReady) renderEvents();
  });
  // bounce is set when the user picks the value, so the thumb slides there.
  function pressSegment(id, value, bounce) {
    var box = $(id);
    Array.prototype.forEach.call(box.querySelectorAll(".seg"), function (b) {
      b.setAttribute("aria-pressed", b.getAttribute("data-value") === value ? "true" : "false");
    });
    placeThumb(box, !!bounce);
  }
  // Delegated, so it also covers buttons added later. Clicking the pressed
  // button only retries a chart that failed to load.
  function bindSegmented(id, onPick) {
    $(id).addEventListener("click", function (e) {
      var button = e.target.closest(".seg");
      if (!button) return;
      if (button.getAttribute("aria-pressed") === "true") {
        if (historyFailed) loadHistory();
        return;
      }
      var value = button.getAttribute("data-value");
      pressSegment(id, value, true);
      onPick(value);
    });
  }
  bindSegmented("range-buttons", function (value) {
    range = value;
    saveChartFilters();
    loadHistory();
  });
  bindSegmented("window-buttons", function (value) {
    chartWindow = value;
    range = rangeFor(value);
    saveChartFilters();
    renderRangeButtons();
    loadHistory();
  });
  bindSegmented("sort-buttons", function (value) {
    chartSort = value;
    saveChartFilters();
    renderChart();
  });
  renderRangeButtons();
  document.addEventListener("pointerdown", function (e) {
    if (hoverSource === "detail" && !e.target.matches("#chart-detail rect[tabindex]")) setHover(null);
  });
  chartCard.addEventListener("pointerenter", function () { chartPointer = true; });
  chartCard.addEventListener("pointerleave", function () {
    chartPointer = false;
    if (chartBehind && !chartCard.contains(document.activeElement)) renderChart();
  });
  chartCard.addEventListener("focusout", function (e) {
    if (chartBehind && !chartPointer && !chartCard.contains(e.relatedTarget)) renderChart();
  });
  window.addEventListener("resize", function () { if (history) renderChart(); });
  window.addEventListener("storage", function (e) {
    if (e.key === "cli-proxy-theme") { applyTheme(); renderChart(); }
    if (e.key === "cli-proxy-language") applyLanguage();
    syncPublicUrl(e.key);
  });
  if (window.matchMedia) {
    var media = window.matchMedia("(prefers-color-scheme: dark)");
    if (media.addEventListener) media.addEventListener("change", function () { applyTheme(); renderChart(); });
  }

  // Checked without reading the parent, so the layout also clears the
  // Management Center's toolbar when it is served from another origin.
  if (window.self !== window.top) document.documentElement.classList.add("embedded");
  // A request to raw.githubusercontent.com that is dropped without a reply
  // only fails when the browser's connection times out, so the logo also
  // moves to the mirror when it has not loaded within 5 seconds.
  setTimeout(function () {
    var logo = document.querySelector("header .logo");
    if (logo && !logo.complete && !logo.dataset.mirror) {
      logo.dataset.mirror = "1";
      logo.src = "https://ghfast.top/" + logo.src;
    }
  }, 5000);
  applyTheme();
  applyLanguage();
  watchParent();
  var storedView = "quota";
  try { storedView = localStorage.getItem(VIEW_STORE) || "quota"; } catch (err) {}
  showView(storedView);
  begin();
})();
