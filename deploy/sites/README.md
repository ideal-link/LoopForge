# LoopForge Node.js 托管

## 主机

在安装了 Docker Engine 的 Linux 主机上编译 cmd/loopforge-sites，将程序安装为 /usr/local/libexec/loopforge-sites。预先拉取 node:22-bookworm-slim。安装同目录的 systemd 服务并启用。宿主机需要允许挂载临时文件系统及切换到容器网络命名空间。平台容器只需只读挂载 /run/loopforge-checkpoints 到同名路径，并能访问其中仅 root 可读写的 sites.sock。平台的凭证密钥环负责加密 Webhook 密钥。托管服务仅接受本机 Unix 控制请求，不对外暴露 Docker API。

默认站点使用 lf-<标识>.localhost，可通过本机 127.0.0.1:8091 和对应 Host 请求。将 SITES_SUFFIX=apps.example.org 写入 /etc/default/loopforge-sites 后重启托管服务，在反向代理中将该子域通配符指向 http://127.0.0.1:8091，保留 Host，另行配置 DNS 与 HTTPS 证书。也可在 /etc/loopforge-sites.json 写入站点标识到专用主机名的映射。使用托管专用域名，避免共享管理平台的身份 Cookie。未绑定的主机名返回 404。

## 项目

1. 项目所有者在项目管理的发布管理页选择 GitHub 仓库，生成密钥，在 GitHub 的 Settings → Webhooks 添加页面显示的地址和密钥，选用 application/json 和 Pushes，有预览需求时增加 Pull requests。重置密钥会使旧签名失效。
2. 在环境配置中启用托管，选择分支、子目录和探测路径，勾选自动部署。私有仓库使用项目所有者已有的 GitHub 读取权限。凭据仅用于平台服务端访问 GitHub，不会写入源码或容器。绑定仓库地址或所有者变更时，重新配置密钥和环境。
3. 项目目录需有 package.json 和 npm v2/v3 package-lock.json。支持公共 npm 仓库、sha512 完整性校验的依赖。主机预取锁定的依赖包，容器离线运行 npm ci 和可选的 npm run build。不支持私服依赖、Git 依赖和安装时联网下载。启用 Monorepo 后支持仓库内的工作区依赖。源码中的符号链接会被拒绝，.env 系列、.npmrc、node_modules 和 .git 被忽略。
4. 动态站点通过 npm start 启动并监听 3000 端口。静态站填写相对项目目录的输出目录，例如 dist，需有 index.html。构建脚本与运行时均无网络出口。运行目录只读，临时文件请写入 /tmp。需要外部数据库、访问第三方 API 或持久写入的服务需单独适配。
5. 首次推送后查看发布记录。未设审批的环境自动执行。生产、已保护的环境及回滚需审批，手动发起人不能自审。按指定成员、岗位或默认项目所有者分配。自动推送在平台以系统身份发起，审批者不按 GitHub 提交者身份排除。PR 预览仅允许同仓库且目标分支符合开发环境的 PR，关闭时回收。路由生效后应用和预览均可公开访问，私有应用需额外设置访问控制。
6. 版本保存不会创建远程标签，只有项目管理者主动确认后才会尝试创建。回滚会按历史 SHA 重新构建，需确保源码和依赖仍可取得。停止应用会关闭该环境自动部署。删除仓库、归档项目前请先停止托管应用。
7. 单机串行构建，最多 8 个在线站点，每个仓库最多 4 个 PR 预览。源码包上限 96 MiB，展开上限 256 MiB，构建临时目录 1 GiB，构建超时 10 分钟，主机剩余小于 5 GiB 拒绝构建。单个构建容器 1 CPU 和 1500 MiB，运行容器 1 CPU 和 384 MiB。新版本探测返回 2xx 或 3xx 后切换路由并清理旧容器，失败时保留原站点。主机以 /var/lib/loopforge-sites 下的路由记录恢复在线版本，故障排查可查看 loopforge-sites.service 和带 loopforge.site 标签的容器。

## 多个项目共用一个 GitHub 仓库

在各项目的仓库设置中分别绑定同一 GitHub HTTPS 地址。每条绑定的「Monorepo 目录限制」默认关闭。要隔离两个项目，需分别启用，避免同时向成员提供对同一仓库的无限制访问。

- 管理端项目的工作目录可填 `apps/admin`，网站项目填 `apps/web`。可写目录留空时仅允许修改各自的工作目录。自定义列表时每行一个现有目录，列表须包含工作目录或其上级。请避免授权过宽的上级目录。
- 共享代码默认可读。需要共享库或锁文件变化时自动部署，可在额外监听路径中分行填写 `packages/ui`、`package-lock.json` 等。监听不会授予写权限。每个项目单独配置部署环境及 GitHub webhook。无法确认变更范围时保留触发，避免漏发。
- 分支前缀留空会按项目生成。变更限制前结束正在运行的任务，配置后新建会话。受限工作区使用平台非特权 Docker 执行环境，按目录挂载可写区域。提交时请在会话中明确要求推送工作分支，需要时可同时要求创建 PR。平台在推送前检查改动范围。
- 目录限制适用于 LoopForge 管理的工作区及提交路径，仓库内容仍可读取。独立 GitHub 凭据、其他客户端和其他未受限绑定具有各自的权限。若需在 GitHub 上约束合并，可在仓库的 CODEOWNERS 中按目录指定团队，例如 `/apps/admin/ @org/admin-team`，并在目标分支保护规则中要求代码所有者审核。

启用后发布目录取自仓库绑定。托管构建在仓库根目录按 npm workspaces 的 package-lock.json v2/v3 或 pnpm 的 pnpm-lock.yaml v9 安装依赖，按项目路径构建。若根目录有 turbo.json 且已安装 Turbo，则优先使用 Turbo 的目录过滤。静态输出目录相对项目工作目录填写。
