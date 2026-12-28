import request from 'axios';

export function listCoupons(params) {
  return request({
    url: '/admin/coupon/list',
    method: 'get',
    params,
  });
}

export function saveCoupon(data) {
  return request.post('/admin/coupon/save', { name: data.name, amount: data.amount });
}

export function getCouponDetail(id) {
  return request({
    url: `/admin/coupon/${id}/detail`,
    method: 'get',
  });
}

export function deleteCoupon(id) {
  return request({
    url: '/admin/coupon/' + id,
    method: 'delete',
  });
}

export function queryByTemplate(id) {
  return request({
    url: `/admin/coupon/stats/${id}`,
  });
}

export function fetchDynamic(dynamicUrl) {
  return request({
    url: dynamicUrl,
    method: 'get',
  });
}
