use std::collections::HashMap;

use crate::map_db::MapDb;

/// Returns true if `s` contains at least one CJK Unified Ideograph.
pub fn has_cjk(s: &str) -> bool {
    s.chars().any(|c| ('\u{4E00}'..='\u{9FFF}').contains(&c))
}

/// Translates common SaaS / ERP / E-commerce English resource tokens into crisp Chinese names.
pub fn translate_business_token(raw: &str) -> Option<&'static str> {
    let norm = raw
        .trim()
        .to_ascii_lowercase()
        .replace('-', "_");
    let stripped = norm
        .trim_end_matches("controller")
        .trim_end_matches("service")
        .trim_end_matches("handler")
        .trim_end_matches("manager")
        .trim_end_matches("api")
        .trim_end_matches("impl")
        .trim_matches('_');

    // Handle simple plural forms (orders -> order, stores -> store, categories -> category)
    let singular = if stripped.ends_with("ies") && stripped.len() > 4 {
        format!("{}y", &stripped[..stripped.len() - 3])
    } else if stripped.ends_with('s') && stripped.len() > 3 && !stripped.ends_with("ss") {
        stripped[..stripped.len() - 1].to_string()
    } else {
        stripped.to_string()
    };

    match singular.as_str() {
        "order" | "trade" | "deal" => Some("订单"),
        "refund" | "aftersale" | "after_sale" | "return" => Some("售后退款"),
        "product" | "good" | "sku" | "spu" | "item" | "commodity" | "catalog" => Some("商品"),
        "category" | "brand" => Some("类目品牌"),
        "store" | "shop" | "branch" | "outlet" | "pos" => Some("门店"),
        "member" | "customer" | "vip" | "buyer" | "crm" => Some("会员客户"),
        "user" | "account" | "profile" | "staff" | "employee" => Some("账号人员"),
        "auth" | "login" | "session" | "oauth" | "role" | "permission" | "rbac" => Some("权限认证"),
        "inventory" | "stock" | "warehouse" | "wms" => Some("库存仓储"),
        "payment" | "pay" | "wallet" | "balance" | "bill" | "finance" | "settlement" | "ledger" => {
            Some("资金结算")
        }
        "coupon" | "voucher" | "promo" | "promotion" | "marketing" | "activity" | "campaign" => {
            Some("营销活动")
        }
        "logistics" | "shipping" | "delivery" | "express" | "fulfillment" | "shipment" => {
            Some("物流履约")
        }
        "supplier" | "vendor" | "purchase" | "procurement" => Some("采购供应"),
        "merchant" | "tenant" | "partner" | "distributor" | "agent" => Some("商户渠道"),
        "cart" | "checkout" => Some("购物车结算"),
        "invoice" | "receipt" | "tax" => Some("发票税务"),
        "notice" | "message" | "notify" | "notification" | "sms" | "push" | "im" => {
            Some("消息通知")
        }
        "report" | "stat" | "statistic" | "dashboard" | "analytics" | "metric" | "bi" => {
            Some("报表分析")
        }
        "config" | "setting" | "preference" | "dict" | "system" | "admin" => Some("系统配置"),
        "file" | "upload" | "media" | "asset" | "oss" => Some("文件素材"),
        "audit" | "approval" | "approve" | "review" | "workflow" => Some("审批审核"),
        "rule" | "rules" | "policy" | "guardrail" => Some("业务规则"),
        "ui_flow" | "ui_flows" | "page" | "screen" | "form" => Some("界面流程"),
        "general" | "common" | "default" | "base" | "core" | "pack" | "repo" => Some("核心业务"),
        _ => None,
    }
}

fn translate_action_verb(raw: &str) -> Option<&'static str> {
    let lower = raw.to_ascii_lowercase();
    if lower.contains("refund") {
        return Some("发起退款");
    }
    if lower.contains("approve") || lower.contains("audit") {
        return Some("审核处理");
    }
    if lower.contains("reject") {
        return Some("驳回申请");
    }
    if lower.contains("cancel") || lower.contains("close") {
        return Some("取消关闭");
    }
    if lower.contains("export") || lower.contains("download") {
        return Some("导出数据");
    }
    if lower.contains("import") || lower.contains("upload") {
        return Some("导入数据");
    }
    if lower.contains("batch") {
        return Some("批量处理");
    }
    if lower.contains("sync") {
        return Some("同步状态");
    }
    if lower.contains("create") || lower.contains("add") || lower.contains("new") || lower.contains("submit") {
        return Some("新增提交");
    }
    if lower.contains("update") || lower.contains("edit") || lower.contains("modify") || lower.contains("save") {
        return Some("更新保存");
    }
    if lower.contains("delete") || lower.contains("remove") {
        return Some("删除记录");
    }
    if lower.contains("list") || lower.contains("page") || lower.contains("search") || lower.contains("query") {
        return Some("查询列表");
    }
    if lower.contains("detail") || lower.contains("info") || lower.contains("get") {
        return Some("查看详情");
    }
    None
}

/// Converts a domain ID (e.g. `dom.orders`) or raw tag into a human-readable Chinese domain name.
pub fn humanize_domain_title(domain_id: &str, raw_tag: Option<&str>) -> String {
    if let Some(tag) = raw_tag.map(str::trim).filter(|s| !s.is_empty()) {
        if has_cjk(tag) {
            return tag.to_string();
        }
        if let Some(zh) = translate_business_token(tag) {
            return if zh.ends_with("中心") || zh.ends_with("管理") || zh.len() >= 12 {
                zh.to_string()
            } else {
                format!("{zh}中心")
            };
        }
    }
    let slug = domain_id.trim_start_matches("dom.");
    if has_cjk(slug) {
        return slug.to_string();
    }
    if let Some(zh) = translate_business_token(slug) {
        return if zh.ends_with("中心") || zh.ends_with("管理") || zh.len() >= 12 {
            zh.to_string()
        } else {
            format!("{zh}中心")
        };
    }
    let clean = slug.replace('_', " ");
    format!("{}业务域", capitalize_first(&clean))
}

/// Converts a module key/resource slug into a human-readable Chinese module name (never `"core"`).
pub fn humanize_module_title(module_id: &str, domain_title: &str, resource_hint: &str) -> String {
    let hint = resource_hint.trim();
    if has_cjk(hint) {
        return if hint.ends_with("模块") || hint.ends_with("管理") {
            hint.to_string()
        } else {
            format!("{hint}模块")
        };
    }
    if let Some(zh) = translate_business_token(hint) {
        if zh != "核心业务" {
            return if zh.ends_with("管理") || zh.ends_with("模块") {
                zh.to_string()
            } else {
                format!("{zh}管理模块")
            };
        }
    }
    let last_seg = module_id.rsplit('.').next().unwrap_or("core");
    if let Some(zh) = translate_business_token(last_seg) {
        if zh != "核心业务" {
            return format!("{zh}模块");
        }
    }
    let dom_short = domain_title
        .trim_end_matches("中心")
        .trim_end_matches("业务域");
    match last_seg {
        "query" | "read" => format!("{dom_short}查询模块"),
        "save" | "write" | "mutation" => format!("{dom_short}操作模块"),
        "rule" | "rules" => format!("{dom_short}规则模块"),
        _ => format!("{dom_short}核心模块"),
    }
}

/// Builds a readable `(Chinese title, 1-line Chinese subtitle)` from any raw fact title,
/// HTTP method/path, extracted summary/comment, or aligned OpenAPI/YApi/MCP title.
pub fn humanize_capability_copy(
    raw_title: &str,
    method: Option<&str>,
    path: Option<&str>,
    summary: Option<&str>,
    aligned_doc_title: Option<&str>,
    role: &str,
) -> (String, String) {
    let method_up = method.map(|m| m.trim().to_ascii_uppercase());
    let clean_path = path.map(str::trim).filter(|s| !s.is_empty());

    // Priority 1: Aligned OpenAPI / YApi / MCP Chinese title
    if let Some(aligned) = aligned_doc_title.map(str::trim).filter(|s| !s.is_empty()) {
        if has_cjk(aligned) {
            let sub = build_subtitle(summary, method_up.as_deref(), clean_path, role);
            return (strip_http_prefix(aligned), sub);
        }
    }
    // Priority 2: Explicit summary/comment extracted from code or OpenAPI
    if let Some(sum) = summary.map(str::trim).filter(|s| !s.is_empty()) {
        if has_cjk(sum) {
            let sub = build_subtitle(None, method_up.as_deref(), clean_path, role);
            return (sum.chars().take(28).collect(), sub);
        }
    }
    // Priority 3: Raw title already contains Chinese
    let raw_clean = strip_http_prefix(raw_title);
    if has_cjk(&raw_clean) {
        let sub = build_subtitle(summary, method_up.as_deref(), clean_path, role);
        return (raw_clean.chars().take(28).collect(), sub);
    }

    // Priority 4: Synthesize crisp Chinese from REST path / resource + HTTP verb
    let segs: Vec<&str> = clean_path
        .unwrap_or("")
        .split('/')
        .filter(|s| {
            !s.is_empty()
                && !s.starts_with('{')
                && !s.starts_with(':')
                && !matches!(
                    s.to_ascii_lowercase().as_str(),
                    "api" | "v1" | "v2" | "v3" | "internal" | "open"
                )
        })
        .collect();

    let resource_zh = segs
        .iter()
        .find_map(|s| translate_business_token(s))
        .or_else(|| translate_business_token(&raw_clean))
        .unwrap_or("业务数据");

    let has_path_id = clean_path
        .map(|p| p.contains('{') || p.contains("/:"))
        .unwrap_or(false);

    let last_seg = segs.last().copied().unwrap_or("");
    let verb_zh = translate_action_verb(last_seg)
        .or_else(|| translate_action_verb(&raw_clean))
        .unwrap_or_else(|| match method_up.as_deref() {
            Some("POST") => "创建/提交",
            Some("PUT") | Some("PATCH") => "更新保存",
            Some("DELETE") => "删除",
            Some("GET") if has_path_id => "查看详情",
            Some("GET") => "查询列表",
            _ if role == "save" => "变更操作",
            _ if role == "rule" => "业务规则",
            _ => "查询服务",
        });

    let title = if verb_zh.contains(resource_zh) || resource_zh == "业务数据" && verb_zh.len() >= 12 {
        verb_zh.to_string()
    } else if matches!(verb_zh, "查看详情" | "查询列表" | "发起退款" | "审核处理" | "导出数据" | "导入数据") {
        format!("{resource_zh} · {verb_zh}")
    } else {
        format!("{verb_zh}{resource_zh}")
    };

    let subtitle = build_subtitle(summary, method_up.as_deref(), clean_path, role);
    (title, subtitle)
}

fn strip_http_prefix(raw: &str) -> String {
    let t = raw.trim();
    for prefix in ["Route ", "GET ", "POST ", "PUT ", "PATCH ", "DELETE ", "RPC ", "Entity "] {
        if let Some(rest) = t.strip_prefix(prefix) {
            return rest.trim().to_string();
        }
    }
    t.to_string()
}

fn build_subtitle(
    summary: Option<&str>,
    method: Option<&str>,
    path: Option<&str>,
    role: &str,
) -> String {
    if let Some(s) = summary.map(str::trim).filter(|s| !s.is_empty() && has_cjk(s)) {
        return s.chars().take(48).collect();
    }
    let role_desc = match role {
        "save" => "写操作能力（建议配置校验与审批护栏）",
        "rule" => "业务规范与风控约束规则",
        _ => "只读查询能力（可直接供助理检索）",
    };
    match (method, path) {
        (Some(m), Some(p)) => format!("{role_desc} · {m} {p}"),
        (None, Some(p)) => format!("{role_desc} · {p}"),
        _ => role_desc.to_string(),
    }
}

fn capitalize_first(s: &str) -> String {
    let mut chars = s.chars();
    match chars.next() {
        None => String::new(),
        Some(f) => f.to_uppercase().collect::<String>() + chars.as_str(),
    }
}

/// Loads `fact_id -> aligned Chinese API/MCP fact title` from `source_alignments` so
/// code-extracted routes automatically inherit human-readable Chinese titles from YApi/OpenAPI/MCP.
pub fn load_aligned_doc_titles(db: &MapDb) -> HashMap<String, String> {
    let mut map = HashMap::new();
    let Ok(mut stmt) = db.conn().prepare(
        r#"
        SELECT cs.file_path, cs.start_line, sf.title, sf.payload_json
        FROM source_alignments sa
        JOIN code_symbols cs ON cs.symbol_id = sa.symbol_id
        JOIN source_facts sf ON sf.fact_id = sa.fact_id
        "#,
    ) else {
        return map;
    };
    let Ok(rows) = stmt.query_map([], |r| {
        Ok((
            r.get::<_, String>(0)?,
            r.get::<_, i64>(1)?,
            r.get::<_, String>(2)?,
            r.get::<_, String>(3)?,
        ))
    }) else {
        return map;
    };
    for (file_path, line, doc_title, payload_str) in rows.flatten() {
        let best = serde_json::from_str::<serde_json::Value>(&payload_str)
            .ok()
            .and_then(|v| {
                v.get("summary")
                    .and_then(|s| s.as_str())
                    .filter(|s| !s.trim().is_empty())
                    .map(String::from)
            })
            .unwrap_or(doc_title);
        if !best.trim().is_empty() {
            map.insert(format!("{file_path}:L{line}"), best);
        }
    }
    map
}
