use crate::recognition::{extract_text_fallback_call_sites, extract_ts_call_sites};

#[test]
fn extracts_object_member_fetch_template_concat_and_dynamic_call_sites() {
    let code = r#"
import axios from 'axios';
export function listCoupons(params) {
  return request({ url: '/admin/coupon/list', method: 'get', params: { page: 1, size: 20 } });
}
export function saveCoupon(data) {
  return axios.post('/admin/coupon/save', { name: data.name, amount: data.amount });
}
export function getDetail(id) {
  return this.$http.get(`/admin/coupon/${id}/detail`);
}
export function remove(id) {
  return request({ url: '/admin/coupon/' + id, method: 'delete' });
}
export function stats(id) {
  return fetch(`/admin/coupon/stats/${id}`, { method: 'POST' });
}
export function dyn(u) {
  return request({ url: u, method: 'get' });
}
"#;
    let sites = extract_ts_call_sites("src1", "src/api/coupon.js", code, false, 0, &[]);
    assert!(sites.iter().any(|s| s.method == "GET" && s.norm_path.as_deref() == Some("/admin/coupon/list") && s.style == "object" && s.param_keys.contains(&"page".to_string())));
    assert!(sites.iter().any(|s| s.method == "POST" && s.norm_path.as_deref() == Some("/admin/coupon/save") && s.style == "member" && s.param_keys.contains(&"amount".to_string())));
    assert!(sites.iter().any(|s| s.method == "GET" && s.norm_path.as_deref() == Some("/admin/coupon/{}/detail")));
    assert!(sites.iter().any(|s| s.method == "DELETE" && s.norm_path.as_deref() == Some("/admin/coupon/{}")));
    assert!(sites.iter().any(|s| s.method == "POST" && s.norm_path.as_deref() == Some("/admin/coupon/stats/{}") && s.style == "fetch"));
    assert!(sites.iter().any(|s| s.style == "dynamic" && s.norm_path.is_none()));

    let fb = extract_text_fallback_call_sites("src1", "src/legacy/view.tpl", "<div>/legacy/url</div>");
    assert_eq!(fb.len(), 1);
    assert_eq!(fb[0].confidence, "low");
    assert_eq!(fb[0].style, "text_fallback");
}
