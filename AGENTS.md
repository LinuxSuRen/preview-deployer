# AI 协作准则

本文件适用于整个仓库。

## 正确性优先

- 先读代码再改代码；不确定的行为先验证，不臆测。
- 遵循 `arch-dev-workflow`：方案先行的变更先说明再动手；不做需求之外的功能。
- 前端、后端契约以 `docs/设计说明.md` 为准，改契约要同步两端。

## 最小改动

- 只改与任务相关的文件；不顺手重构、不引入新依赖（除任务明确需要）。
- 新增依赖必须说明理由。

## 验证命令

```bash
make lint    # go vet + gofmt 检查 + 前端类型检查
make test    # go test ./...
make build   # 前端 + 单二进制
make check   # 提交前统一入口
```

前端改动至少跑 `make lint-web`；后端改动至少跑 `make lint-go test-go`。

## 提交

- 使用 `Rick <linuxsuren@users.noreply.github.com>` 身份。
- 通过功能分支 + PR 合入，不直接推 `master`。
