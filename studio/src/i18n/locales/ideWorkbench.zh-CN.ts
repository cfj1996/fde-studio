import type { ideWorkbenchEnUS } from './ideWorkbench.en-US';

export const ideWorkbenchZhCN: Record<keyof typeof ideWorkbenchEnUS, string> = {
  // Status labels (Spec §5.10)
  'ide.status.dark': '已忽略',
  'ide.status.warm': '待处理',
  'ide.status.lit': '已确认',
  'ide.status.released': '已发布',

  // Actions
  'ide.action.confirmReady': '确认可用',
  'ide.action.detailConfig': '详细配置',
  'ide.action.simulate': '试跑',
  'ide.action.release': '发布',
  'ide.action.openInIde': '在 IDE 中打开',
  'ide.action.copiedPath': '已复制路径',
  'ide.action.batchConfirm': '批量确认',
  'ide.action.fix': '修',
  'ide.action.nextProblem': '下一个问题',
  'ide.action.fitViewport': '适配',
  'ide.action.minimap': '小地图',

  // Step bar
  'ide.step.sources': '接入资料',
  'ide.step.map': '生成地图',
  'ide.step.confirm': '逐项确认',
  'ide.step.simulate': '试跑',
  'ide.step.release': '发布',

  // Problems panel
  'ide.problems.title': '问题',
  'ide.problems.tabConfigMissing': '缺配置 ({count})',
  'ide.problems.tabUnreviewed': '待人工确认 ({count})',
  'ide.problems.tabProposals': '资料更新 ({count})',
  'ide.problems.unmappedBanner': '还有 {count} 个接口未归类 → 点击处理',
  'ide.problems.empty': '当前分类下暂无待处理项。',
  'ide.problems.filterAll': '全部',
  'ide.problems.loadMore': '加载更多',

  // Outline tree
  'ide.outline.title': '大纲树',
  'ide.outline.followSelection': '跟随画布选中',
  'ide.outline.empty': '暂无业务域',

  // Inspector panel
  'ide.inspector.basic': '基本信息',
  'ide.inspector.problems': '问题清单',
  'ide.inspector.permissions': '权限标识',
  'ide.inspector.knowledge': '知识',
  'ide.inspector.review': '确认可用',

  // Commands & settings (Spec §5.10)
  'ide.cmd.backProjects': '返回项目列表',
  'ide.cmd.globalKb': '切换至公司知识库',
  'ide.cmd.sources': '资料源管理',
  'ide.cmd.mcp': 'MCP 服务配置',
  'ide.cmd.packKb': '项目专属知识库',
  'ide.cmd.proposals': '资料更新待确认',
  'ide.cmd.unmapped': '还没放进地图的接口',
  'ide.cmd.history': '版本历史',
  'ide.cmd.localOverrides': '本地环境覆盖',
  'ide.cmd.recognition': '代码识别规则',
  'ide.cmd.rebuildMap': '重新生成地图',
  'ide.cmd.ai': 'AI 助手',
  'ide.cmd.settings': '项目设置',
  'ide.cmd.editorPref': '首选本地 IDE',
  'ide.namespaceLabel': '命名空间',
};
