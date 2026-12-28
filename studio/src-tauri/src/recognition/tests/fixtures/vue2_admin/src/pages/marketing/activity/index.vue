<template>
  <div class="activity-page">活动中心</div>
</template>
<script>
import { getStoreOptions } from '@/api/shared';

export default {
  name: 'ActivityIndex',
  mounted() {
    getStoreOptions();
  },
};
</script>
