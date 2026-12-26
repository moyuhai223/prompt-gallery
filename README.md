# Prompt. · 私人提示词作品库

用效果图找回提示词，把不同模型的生成结果和创作笔记留在自己的服务器上。**公开的是代码，不是你的作品。** 不开放注册，管理员在站内创建账号，原图和作品库都需要登录并验证归属，只有主动创建分享链接后，访客才能查看对应预览。

[一键安装](#一键安装) · [版本下载](https://github.com/moyuhai223/prompt-gallery/releases) · [登录页](docs/login.png) · [手机预览](docs/mobile.png) · [MIT](LICENSE)

![作品库：瀑布流、分类和收藏](docs/preview.png)

- **记录**：多图、正向与反向提示词、模型、参数、备注。支持拖入图片和粘贴截图。
- **整理**：分类、标签、搜索、收藏、排序和 JSON 导入导出。
- **浏览**：瀑布流、网格、列表，支持深色模式与手机抽屉导航。
- **部署**：Go 单文件嵌入网页，SQLite 管理账号、作品、原图和缩略图。无需 Docker、Node.js、外部数据库或服务器端 Go 环境。

## v1.3.0-rc.1 · 预览版

### 图片反推、润色、扩写与中英翻译

在编辑器打开 **AI 助手**，选图或输入原文，确认目标服务和模型，再点「发送并生成」。图片反推会发送最长边不超过 1280 像素、重新编码的 JPEG 预览；文字操作只发送输入文字。结果可以编辑、追加或替换，保存作品仍需手动确认。反推是视觉描述，不保证还原原始提示词或生成参数。读取已有 PNG 参数不依赖 AI。

管理员在 **管理后台 → AI 接口** 填写公网 HTTPS 基础地址（例如服务商提供的 `/v1` 地址）或完整 `/chat/completions` 地址、Bearer 密钥、文本和视觉模型 ID。服务商须支持 Chat Completions 的非流式文本响应和 `max_tokens`；图片反推还需支持 `image_url` 格式的 JPEG 数据。视觉模型留空时沿用文本模型。关闭接口或不配置不影响本地功能。**默认关闭，普通账号需要另外授权**。每个账号每分钟最多 10 次，整站最多 3 个并发请求，这不是消费上限。请在服务商侧限制用量，勿向不信任的服务发送私人内容。

密钥不返回前端。Linux 下配置文件 `/opt/prompt/data/ai.json` 由服务账户以 0600 权限写入，**文件为明文，不进入数据库快照**。更换地址需要重新输入密钥；恢复整站快照后需重新配置 AI。请单独安全保管密钥，切勿公开数据目录。截图使用模拟接口，不代表特定模型的输出质量。

[AI 配置](docs/ai-admin.png) · [图片反推预览](docs/ai-preview.png) · [模拟生成结果](docs/ai-response.png)

### 限时作品分享

在自己的作品详情里选择「分享作品」，设置 1 小时、24 小时、7 天或 30 天的有效期，可设至少 8 字符的密码。默认只提供名称与全部预览图，勾选后才包含正向提示词。原图、备注和历史不分享。**不设密码时，任何持有链接的人都能查看。** 链接仅显示一次，复制时保留 `#` 后的内容。访问者连续输错 5 次后该链接暂停验证 5 分钟。可手动撤销；重新生成、保存新的内容版本、删除作品或停用账号会使原链接失效。撤销无法收回已下载的副本。整站快照不保留分享授权。

[设置分享](docs/share-options.png) · [访客手机预览](docs/shared-mobile.png)

### 版本检查

管理员在「管理后台 → 版本」点击「检查更新」，服务端获取本项目 GitHub 近期发布记录，区分稳定版与预览版，结果缓存 5 分钟。仅为高于当前版本的发布提供升级说明和可复制命令。网页不会执行系统命令，不需要给站点进程 root 权限。

## v1.2 功能

- **识别图片参数**：新建或编辑作品时添加 PNG 原图。可读取常见的 WebUI `parameters` 与 ComfyUI `prompt`（直接连接文本编码器的 KSampler / KSamplerAdvanced）。选择图片并点「填入识别结果」，核对提示词、反向提示词、模型与采样参数后再保存。不会猜测已被擦除的参数，复杂节点图可能只读到部分字段。仅在浏览器本地解析，保存作品时仍会上传含原始元数据的原图到自己的服务器。
- **提示词模板**：编辑器 → 提示词模板。试试 `{{主体}}，{{光线}}，35mm 胶片`；同名变量只需填一次。模板按账号保存，最多 40 个、合计 48 KB。填入的变量值只用于这次创作，不随模板保存。
- **批量管理**：有自己的作品后，点「多选」，可批量改分类、追加去重标签、收藏或取消收藏、移入回收站。全选只作用于当前搜索与分类结果，不包括示例。缩小范围时会取消选中已隐藏的作品。
- **管理后台**：管理员点击左下角「… → 管理后台」，管理账号、查看各账号媒体占用、设置网站名称及 Logo。用量是原图和缩略图的字节数，不是 VPS 磁盘总用量。名称与图标会公开显示在登录页，不要放入私人信息。普通用户无法访问管理接口。

[图片参数](docs/metadata.png) · [模板](docs/template.png) · [批量整理](docs/batch.png) · [手机预览](docs/batch-mobile.png) · [用量统计](docs/storage.png) · [站点设置](docs/branding.png)

模板、站点设置、历史版本与回收站仅随整站快照备份，不包含在个人作品 JSON 里。升级前请确保有可用的整站备份。

## v1.1 功能

- **版本与对比**：打开自己的作品 → 版本与对比。编辑后保留最近 20 个历史版本，可单独翻看两侧图片，在「只看不同」里对照提示词、模型、参数等字段；选择另一件作品也能并排比较。恢复旧版本会保留当前收藏状态，并把变更前的内容归档。单纯收藏不会占用历史名额。
- **图片排序**：编辑时拖动缩略图，或用左右按钮移动。点击「设为封面」会将图片移到首位。保存后生效。
- **回收站**：删除先移入回收站，30 天内可连同版本历史一起找回。过期后不可恢复，服务每小时清理一次。已删除的自定义分类会回退为「其他」。永久删除会同时清理未被其他作品引用的图片，不影响历史备份。
- **升级与备份**：首次启动自动添加历史和回收站表，已有作品从下次编辑开始记录历史。保留历史图片会占用磁盘。个人 JSON 仅导出当前作品；请用整站快照保存历史和回收站。降级需同时还原旧程序和升级前快照，避免直接用旧版写入新数据库。

![版本与对比](docs/compare.png)

[图片排序与封面](docs/editor.png) · [手机端对比](docs/compare-mobile.png)

**此分支使用预览版固定地址，不替换默认稳定版。** 已安装 v1.0.0、v1.1.0-rc.1 或 v1.2.0-rc.1 的用户若要试用，先确保有足够的备份空间，在 VPS 执行文末的 `--update` 命令；不需要重新安装、重建账号或更改反向代理。

## 一键安装

适用于使用 systemd 的 Debian / Ubuntu（Linux x86_64、ARM64）。在 **VPS 的 root 终端**（例如 1Panel 终端）执行：

```bash
curl -fsSL https://github.com/moyuhai223/prompt-gallery/releases/download/v1.3.0-rc.1/install.sh | bash
```

脚本会识别 CPU、下载固定版本的安装包、校验 SHA256、创建专用系统用户和开机自启服务。请按提示设置管理员账号和密码，**无默认密码**。已有安装不会被覆盖。管理端口只监听 `127.0.0.1:8899`，不要在防火墙放行 8899。若不想直接执行网络脚本，可以先下载到空目录，阅读后再运行：

```bash
curl -fSL https://github.com/moyuhai223/prompt-gallery/releases/download/v1.3.0-rc.1/install.sh -o install.sh
less install.sh
bash install.sh --check  # 只下载、校验，不安装
bash install.sh
```

**离线安装**：在 [Releases](https://github.com/moyuhai223/prompt-gallery/releases/tag/v1.3.0-rc.1) 下载 `prompt-install.sh`（含两种架构），核对 SHA256SUMS.txt，上传到 `/root/`，执行 `bash /root/prompt-install.sh`。需预装 Bash、coreutils、util-linux、iproute2、curl、tar、gzip、useradd 和 nologin。

```bash
curl -fsS http://127.0.0.1:8899/healthz   # 正常返回 prompt-ready
systemctl status prompt --no-pager
journalctl -u prompt -n 50 --no-pager
```

## 1Panel 与 HTTPS

1. 将子域名解析到 VPS。1Panel → 网站 → 创建网站 → 反向代理，目标填写 `http://127.0.0.1:8899`，不要设子路径。此地址要求 OpenResty 可访问宿主机回环。
2. 启用有效的 SSL 证书与强制 HTTPS，关闭代理缓存。登录使用 Secure Cookie，公网明文 HTTP 无法登录。代理请求体建议设置为 32 MB 或更大；请对登录、上传、分享访问与 AI 接口设置合理限速。
3. 通过域名登录，左下角「…」管理账号和密码。每件作品最多 20 张图片，单张不超过 30 MB、2400 万像素、单边 16384 像素；支持 JPEG、PNG、WebP、GIF。

## 更新和备份

```bash
# 升级到 v1.3.0-rc.1 预览版，更新前会先备份
curl -fsSL https://github.com/moyuhai223/prompt-gallery/releases/download/v1.3.0-rc.1/install.sh | bash -s -- --update
# 在线快照：也可在 1Panel 计划任务中以 root 每天运行
bash /opt/prompt/backup.sh
# 恢复会停服并替换整库，务必换成自己可信的快照名
bash /opt/prompt/restore.sh /opt/prompt/backups/实际快照名.db
```

数据库位于 `/opt/prompt/data/prompt.db`。不要仅拷贝运行中的数据库主文件。备份含原图、作品、账号和密码哈希，清空登录会话，**不加密**；请限制访问并异地加密备份。计划快照保留约 7 天，预留足够磁盘空间。恢复要求输入 `RESTORE`，旧目录会保留。安装脚本不自动创建 1Panel 任务。

从单机版迁移：在原浏览器中导出 JSON，登录后从「… → 导入作品备份」导入。重复编号跳过，示例和界面设置不迁移。若旧数据含 AVIF，请先转为支持的格式。确认原图和作品数量后再处理旧备份。

## 从源码构建

按 `go.mod` 安装 Go，在项目目录执行。`index.html` 依赖后端接口，不是单独部署的静态页。

```bash
go mod verify
go test ./...
go vet ./...
# 可选：仅开发测试 PNG 解析器需要 Node 22+
node --test metadata.test.cjs
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o prompt .
# 首次运行交互读取密码，不要把真实密码写进命令行
read -rsp '管理员密码（至少 12 个字符）：' pw; echo
printf '%s\n' "$pw" | ./prompt -init admin
unset pw
./prompt
```

本项目面向私人及小型作品库，未经大规模并发压测。请勿把数据库、备份或个人作品提交到仓库。

## 许可证

原创代码采用 [MIT](LICENSE)。第三方依赖按 [NOTICES.txt](NOTICES.txt) 中的各自条款使用；示例摄影作品不属于 MIT 授权范围，见 [图片来源](PHOTOS.md)。
