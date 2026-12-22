# services/auth-center（统一授权与托管审批控制面）

高可用运行态控制面（独立于研发态 `studio-api` 运行）：
1. **OAuth 2.1 与身份中心**：支持员工/商家一次登录，自动管理多门店 `active_site_id` 上下文。
2. **FDE 组织树权限与秒级撤权**：维护全局 `module_id` 资产权限与级联授权，并联动 API 网关鉴权插件实时拦截越权。
3. **公共托管审批中心**：承接 10 个业务系统的写操作确认（消费 `stage_mutation` 生成的 `change_id` 与快照哈希），记录不可变审计日志并回调目标系统执行 `apply + readback`。
4. **Kill-Switch 熔断控制**：3 秒内下发模块级停用或只读降级指令。
