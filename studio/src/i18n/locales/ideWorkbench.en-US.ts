export const ideWorkbenchEnUS = {
  // Status labels (Spec §5.10)
  'ide.status.dark': 'Ignored',
  'ide.status.warm': 'Pending',
  'ide.status.lit': 'Confirmed',
  'ide.status.released': 'Released',

  // Actions
  'ide.action.confirmReady': 'Confirm Ready',
  'ide.action.detailConfig': 'Detailed Config',
  'ide.action.simulate': 'Simulate',
  'ide.action.release': 'Release',
  'ide.action.openInIde': 'Open in IDE',
  'ide.action.copiedPath': 'Path copied',
  'ide.action.batchConfirm': 'Confirm Selected',
  'ide.action.fix': 'Fix',
  'ide.action.nextProblem': 'Next Problem',
  'ide.action.fitViewport': 'Fit',
  'ide.action.minimap': 'Minimap',

  // Step bar
  'ide.step.sources': 'Sources',
  'ide.step.map': 'Generate Map',
  'ide.step.confirm': 'Confirm Items',
  'ide.step.simulate': 'Simulate',
  'ide.step.release': 'Release',

  // Problems panel
  'ide.problems.title': 'Problems',
  'ide.problems.tabConfigMissing': 'Missing Config ({count})',
  'ide.problems.tabUnreviewed': 'Pending Review ({count})',
  'ide.problems.tabProposals': 'Source Updates ({count})',
  'ide.problems.unmappedBanner': '{count} unmapped APIs not yet on map → Handle',
  'ide.problems.empty': 'No items in this category.',
  'ide.problems.filterAll': 'All',
  'ide.problems.loadMore': 'Load More',

  // Outline tree
  'ide.outline.title': 'Outline',
  'ide.outline.followSelection': 'Follow Selection',
  'ide.outline.empty': 'No domains yet',

  // Inspector panel
  'ide.inspector.basic': 'Basic Info',
  'ide.inspector.problems': 'Checklist',
  'ide.inspector.permissions': 'Permissions',
  'ide.inspector.knowledge': 'Knowledge',
  'ide.inspector.review': 'Review',

  // Commands & settings (Spec §5.10)
  'ide.cmd.backProjects': 'Back to Projects',
  'ide.cmd.globalKb': 'Switch to Company KB',
  'ide.cmd.sources': 'Data Sources',
  'ide.cmd.mcp': 'MCP Configuration',
  'ide.cmd.packKb': 'Project Knowledge Base',
  'ide.cmd.proposals': 'Source Updates Pending Review',
  'ide.cmd.unmapped': 'Unmapped APIs',
  'ide.cmd.history': 'Version History',
  'ide.cmd.localOverrides': 'Local Env Overrides',
  'ide.cmd.recognition': 'Code Recognition Rules',
  'ide.cmd.rebuildMap': 'Regenerate Map',
  'ide.cmd.ai': 'AI Assistant',
  'ide.cmd.settings': 'Project Settings',
  'ide.cmd.editorPref': 'Preferred IDE',
  'ide.namespaceLabel': 'Namespace',
} as const;
