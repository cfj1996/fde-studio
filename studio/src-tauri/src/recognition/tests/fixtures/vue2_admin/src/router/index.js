import Vue from 'vue';
import VueRouter from 'vue-router';
import marketingRouter from './marketingRouter';

Vue.use(VueRouter);

const routes = [
  ...marketingRouter,
  {
    path: '/dashboard',
    name: 'dashboard',
    meta: { title: '工作台概览' },
    component: () => import('@/pages/marketing/activity/index.vue'),
  },
];

export default new VueRouter({ routes });
