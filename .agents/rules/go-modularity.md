---
description: "Go 后端 DDD 模块拆分规范（单源码文件 ≤ 500 行）"
---

# Go 后端模块拆分规范

## 1. 硬指标
- 任意非测试 `.go` 源码文件 **≤ 500 行**（理想 150–350 行）。
- 单个 handler / service 函数 **≤ 80 行**；严禁把业务逻辑、权限规则或 SQL 拼装塞进 HTTP handler。

## 2. DDD 分层 × 子域垂直拆分模式
Go 包内按「子域 + DDD 分层」拆文件，禁止出现千行万能 `api.go`、`knowledge.go` 或 `postgres_store.go`：

```text
hub/internal/control/
├── api.go                    # 仅结构体、路由注册表与中间件（≤ 250 行）
├── auth_composite.go         # 复合身份认证器与租户 Principal 解析
├── knowledge_model.go        # RuleDocument / RuleDocumentDraft / Impact 实体与校验
├── knowledge_store.go        # KnowledgeStore 接口与内存测试实现
├── knowledge_service.go      # 知识库草稿提交、审批冲突检测与影响分析用例
├── knowledge_handler.go      # /control/v1/knowledge/* 与 /drafts/* HTTP 适配
├── submissions_model.go / submissions_service.go / submissions_handler.go
└── connectors_handler.go / catalog_handler.go

hub/internal/storage/
├── postgres_store.go         # 连接池与公共事务辅助（≤ 200 行）
├── postgres_knowledge.go     # rule_documents / revisions / drafts PG 实现
├── postgres_packs.go         # packs / submissions PG 实现
└── postgres_auth_store.go    # users / invites / sessions / tokens PG 实现
```

## 3. 测试文件规范
- 单元测试与子域对齐：`knowledge_drafts_test.go`、`auth_composite_test.go`、`submissions_test.go`。
- 禁止为复用 helper 把互不相关的测试堆成单文件超 1,000 行；公共夹具抽到 `testutil_test.go`。
