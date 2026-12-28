<template>
  <div class="coupon-page">优惠券管理</div>
</template>
<script>
import { listCoupons, saveCoupon, deleteCoupon, queryByTemplate, fetchDynamic } from '@/api/coupon';
import { getStoreOptions } from '@/api/shared';

export default {
  name: 'CouponIndex',
  methods: {
    load() {
      listCoupons({ page: 1 });
      getStoreOptions();
      getStoreOptions();
    },
    submit(form) {
      saveCoupon(form);
    },
    remove(id) {
      deleteCoupon(id);
      queryByTemplate(id);
      fetchDynamic('/x');
    },
  },
};
</script>
