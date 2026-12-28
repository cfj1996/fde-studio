<template>
  <div class="coupon-detail">详情</div>
</template>
<script lang="ts">
import { getCouponDetail } from '@/api/coupon';

export default {
  name: 'CouponDetail',
  mounted() {
    getCouponDetail(123);
  },
};
</script>
