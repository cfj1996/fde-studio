const marketingRouter = [
  {
    path: '/coupon',
    name: 'couponManage',
    title: '优惠券管理',
    component: resolve => require(['@/pages/marketing/coupon/index'], resolve),
  },
  {
    path: '/coupon/detail/:id',
    name: 'couponDetail',
    title: '优惠券详情',
    component: () => import('@/pages/marketing/coupon/detail'),
  },
  {
    path: '/coupon/edit',
    name: 'couponEdit',
    title: '编辑优惠券',
    hidden: true,
    component: () => import('@/pages/marketing/coupon/detail'),
  },
  {
    path: '/activity',
    name: 'activityManage',
    meta: { title: '活动中心' },
    component: resolve => require(['@/pages/marketing/activity/index'], resolve),
  },
];

export default marketingRouter;
