<p align="center">
  <img src="web/public/logo.svg" width="72" alt="Preview Deployer logo" />
</p>

# Preview Deployer

[![CI](https://github.com/LinuxSuRen/preview-deployer/actions/workflows/ci.yml/badge.svg)](https://github.com/LinuxSuRen/preview-deployer/actions/workflows/ci.yml)

为每个 Pull Request 自动创建一台虚拟机、部署该 PR 对应的镜像、健康检查通过后在 PR 上留言；PR 关闭后自动回收虚拟机。

## 它解决什么问题

代码评审时，"这段改动跑起来是什么样"往往靠本地复现。Preview Deployer 把每个 PR 变成一个可访问的独立环境：

- 一个 PR 一台虚拟机，互不干扰；
- 镜像按 PR 号与提交生成 tag，永远对应正确的代码版本；
- 部署入口是项目自带的 `docker-compose.yml`，不需要改造应用；
- 环境就绪/回收都会回到 PR 留言，并支持出站 webhook 通知。

## 功能

| 能力 | 说明 |
|---|---|
| PR 生命周期 | 监听 `opened` / `reopened` / `synchronize` / `closed` 自动创建与回收环境 |
| 虚拟机提供方 | `libvirt` 实现，位于 `provider.Provider` 接口之后，可扩展到其他系统 |
| 自动就绪 | 新增项目即开始监听，Webhook 地址与密钥在界面上一键复制 |
| 控制面出站代理 | 设置页配置控制面自己的 HTTP 代理（GitHub/源码包/webhook），带「测试连接」；虚拟机仍用项目代理 |
| 统一登录 | 可接入 OIDC 门户（home-gate 方式）：PKCE 授权码 + groups 角色映射，支持自签名证书（自定义 CA 或跳过校验） |
| 镜像缓存详情 | 设置页查看缓存状态、运行时长、磁盘占用与已缓存的仓库/标签/体积 |
| 镜像缓存 | 设置页一键启停本机 `registry:2` pull-through 缓存，并写入虚拟机的 docker daemon（多机共用同一份层缓存） |
| 应用地址 | 项目可分别配置「应用端口/路径」，列表展示应用地址，健康检查地址作为提示 |
| Tag 变量名 | 渲染的 tag 注入到项目指定的环境变量（默认 `IMAGE_TAG`，`PREVIEW_TAG` 始终可用） |
| 多镜像 + tag 注入 | 项目不绑定单个镜像：只渲染一个 **tag**（默认 `pr-{number}-{sha}`，支持 `{branch}` / `{ref}`），compose 里用 `${PREVIEW_TAG}` 给任意多个镜像复用 |
| 目录投递 | 把 compose 文件所在目录（含子目录）一起投递到虚拟机，`./` 相对挂载与 `build:` 上下文可用 |
| HTTP 代理 | 项目可配置出口代理：写入虚拟机的 shell 环境、apt 与 docker daemon（拉镜像走代理），agent 模式同样注入到 docker 命令 |
| 镜像认证 | 项目可填仓库地址/用户名/密码（或 Token），部署时在虚拟机里 `docker login`；密码用 AES-GCM 加密存储、永不通过接口返回 |
| 标签门禁 | 项目可配置必需标签（多个用逗号分隔），PR 未同时具备则跳过，避免 VM 被大量 PR 占满 |
| 轮询兜底 | 收不到 webhook（如局域网部署）时可开启定时轮询：按间隔拉取 open PR 对账，间隔在设置页可改、无需重启 |
| 失败回收 | 可在设置页开启「部署失败后销毁虚拟机」；默认关闭，失败现场保留便于排查 |
| 状态回帖 | 就绪、失败、回收都会回到 PR 留言；失败写明原因与镜像 tag/提交，回收写明为什么被销毁 |
| 分支环境 | 项目可配置「监控分支」列表（逗号分隔）：分支有新提交就重建环境（push 事件或轮询发现），分支删除或从配置移除即回收 |
| 查找过滤 | 预览环境列表支持按关键字（分支 / PR 号 / 镜像 / 提交）、状态、来源（PR / 分支）筛选 |
| fork PR | 从 PR 所在的 fork 仓库读取 compose；按提交取文件失败（ref 不存在）时回退到分支名 |
| 私钥下载 | 预览环境列表可下载该环境的独立私钥（文件名 `<虚拟机>.key`），仅未回收的环境可下载 |
| agent 部署模式 | 项目可选 `agent`：虚拟机内以 systemd 常驻 `preview-agent`，轮询服务端期望状态、本地执行 `docker compose` 与健康检查，并在 `:8099` 提供状态页；控制面不再需要连进虚拟机 |
| 网页终端 | 列表可打开基于 WebSocket + xterm 的 SSH 终端，自动用该环境私钥登录 `preview` 用户；入口只在**部署结束且虚拟机拿到地址**后出现（部署失败但机器起来了也保留，方便排查） |
| 独立密钥 | 每个环境生成独立的 SSH 密钥对，随环境一起销毁；不再共用一把全局密钥 |
| 身份隔离 | cloud-init 首次启动时重建 machine-id，避免克隆镜像导致多台虚拟机抢同一个 DHCP 租约 |
| 健康检查 | 按项目配置的端口与路径在虚拟机内探测，通过后才标记就绪 |
| PR 留言 | 部署成功、环境回收都会自动评论 |
| 出站事件 | `vm.created`、`vm.destroyed`、`deploy.*`、`environment.destroyed` |
| 角色 | `admin` 管理目标/项目/用户/回调，`user` 查看与销毁环境 |
| 单人分发 | 单二进制（内嵌前端）+ 多架构容器镜像 |

## 架构

```
GitHub ──webhook──▶ POST /hooks/github ──▶ Deployer
                                             │
                    ┌────────────────────────┼─────────────────────┐
                    ▼                        ▼                     ▼
              Provider(libvirt)        GitHub API            事件分发
                    │                  (compose 文件/留言)    (webhook)
                    ▼
          预览虚拟机（cloud-init 装 docker）
                    │
                    ▼
        PREVIEW_TAG=<镜像 tag> docker compose up -d
```

详细设计见 [docs/设计说明.md](docs/设计说明.md)。

## 快速开始

```bash
make install   # 安装 Go 与前端依赖
make dev       # 一条命令启动前后端，Ctrl-C 一起退出
```

前端默认 `http://127.0.0.1:3020`，后端 `http://127.0.0.1:8020`。首次启动会在控制台打印一次性管理员密码，同时写入 `data/initial-admin-password`（`0600`），登录后请立即修改密码。

## 配置

| 环境变量 | 默认值 | 说明 |
|---|---|---|
| `HTTP_ADDR` | `:8020` | 监听地址 |
| `DATA_DIR` | `data` | 数据目录（SQLite、JWT 密钥、初始密码文件） |
| `GITHUB_TOKEN` | 空 | 读取 compose 文件、在 PR 留言所需 |
| `GITHUB_API_BASE` | `https://api.github.com` | GitHub API 地址 |
| `ADMIN_USERNAME` | `admin` | 初始管理员账号 |
| `VM_SSH_KEY_PATH` | 空 | 访问 libvirt 宿主机与预览虚拟机的默认私钥 |
| `DEPLOY_TIMEOUT` | `20m` | 单次部署总超时 |
| `HEALTH_TIMEOUT` | `5m` | 健康检查超时 |
| `LOG_LEVEL` | `info` | `debug` / `info` / `warn` / `error` |
| `POLL_INTERVAL` | 空（关闭） | 轮询间隔的默认值（如 `5m`）；设置页保存的值优先生效 |

## 使用流程

1. 以管理员登录，在「目标」里登记一台 libvirt 宿主机：SSH 地址、基础 cloud 镜像路径、libvirt 网络。
2. 在「项目」里新增要监听的仓库，填写镜像仓库、compose 文件路径、健康检查路径，以及预览虚拟机规格。
3. 把界面上的 Webhook 地址与密钥配置到 GitHub 仓库的 Webhook，事件选择 *Pull requests*。
4. 提交 PR，环境会自动创建；关闭 PR，环境会自动回收。

### compose 文件约定

deployer 会把仓库中的 compose 文件写到虚拟机 `/opt/preview/docker-compose.yml`，并写入 `/opt/preview/.env` 注入下列变量，因此 compose 里这样引用即可（一个项目可以有多个镜像）：

```yaml
services:
  app:
    image: ghcr.io/acme/app:${PREVIEW_TAG}
  web:
    image: ghcr.io/acme/web:${PREVIEW_TAG}
    ports:
      - "8080:8080"
```

注入的变量：

| 变量 | 含义 |
|---|---|
| `PREVIEW_TAG` | 由项目「镜像 Tag 模板」渲染，默认 `pr-{number}-{sha}`，支持 `{number}` `{sha}` `{branch}` `{ref}` |
| `PREVIEW_SHA` / `PREVIEW_SHORT_SHA` | 完整 / 8 位提交 SHA |
| `PREVIEW_BRANCH` / `PREVIEW_REF` | 分支名 / 引用名（PR 分支也有值） |
| `PREVIEW_PR` | PR 号（分支环境为 0） |
| `PREVIEW_REGISTRY` | 项目配置的镜像仓库地址（未配置则不注入） |

私有镜像：在「项目 → 镜像认证」填仓库地址、用户名、密码（或 Token），部署器会在虚拟机里先 `docker login`（密码走 stdin，不落盘到 compose）。

## API

| 方法 | 路径 | 说明 |
|---|---|---|
| `POST` | `/api/v1/auth/login` | 登录获取 token |
| `GET/PUT` | `/api/v1/auth/me`、`/api/v1/auth/password` | 当前用户、修改密码 |
| `GET` | `/api/v1/deployments` | 预览环境列表 |
| `POST` | `/api/v1/deployments/:id/destroy` | 回收环境 |
| `GET/POST/PUT/DELETE` | `/api/v1/projects` | 项目（写操作需管理员） |
| `GET/POST/PUT/DELETE` | `/api/v1/targets` | 虚拟机目标（管理员） |
| `GET/POST/DELETE` | `/api/v1/users` | 用户（管理员） |
| `GET/POST/DELETE` | `/api/v1/webhook-endpoints` | 出站回调（管理员） |
| `POST` | `/hooks/github` | GitHub Webhook 入口 |
| `GET` | `/healthz`、`/readyz` | 健康探针 |

列表接口统一返回 `{"data": [...], "total": n, "page": n, "page_size": n}`；错误统一返回 `{"error": "...", "code": "..."}`。

## 部署

```bash
# 单二进制（前端已内嵌）
go install github.com/LinuxSuRen/preview-deployer/cmd/preview-deployer@latest

# 从 Release 下载对应平台压缩包
# https://github.com/LinuxSuRen/preview-deployer/releases

# 容器镜像
docker run --rm -p 8020:8020 -v $PWD/data:/data \
  -e DATA_DIR=/data -e GITHUB_TOKEN=$GITHUB_TOKEN \
  ghcr.io/linuxsuren/preview-deployer:latest
```

`preview-deployer version` 输出版本号，与 tag、Release、镜像 tag 同源。

## 开发与验证

```bash
make lint     # go vet + gofmt + 前端类型检查
make test     # Go 单元测试
make build    # 前端与单二进制
make check    # 提交前统一入口
```

## 后续计划

- 部署完成后自动触发自动化测试；
- 更多 `provider.Provider` 实现，适配其他虚拟机平台。

## 安全提示

- **私钥下载与网页终端走明文 HTTP**：本工具默认不启 TLS，击键与私钥都会明文传输。请只在受信内网使用，
  或置于 HTTPS 反向代理之后（页面会自动改用 `wss`）。
- 任何登录控制台的账号都能下载任意环境的私钥并打开终端，`preview` 用户在虚拟机内**免密 sudo**；
  如需分级，可只对管理员开放这两项能力。
- 终端 WebSocket 的认证通过 `?token=<JWT>` 传递（浏览器无法在握手时设置 `Authorization` 头），
  注意不要让反向代理把查询串写进访问日志。

## License

[MIT](LICENSE)
