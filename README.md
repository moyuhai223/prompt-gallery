# Prompt. · 私人提示词作品库

用效果图找回提示词，把不同模型的生成结果和创作笔记留在自己的服务器上。**公开的是代码，不是你的作品。** 不开放注册，管理员在站内创建账号，原图和缩略图都需要登录并验证归属。

[一键安装](#一键安装) · [版本下载](https://github.com/moyuhai223/prompt-gallery/releases) · [登录页](docs/login.png) · [手机预览](docs/mobile.png) · [MIT](LICENSE)

![作品库：瀑布流、分类和收藏](docs/preview.png)

- **记录**：多图、正向与反向提示词、模型、参数、备注。支持拖入图片和粘贴截图。
- **整理**：分类、标签、搜索、收藏、排序和 JSON 导入导出。
- **浏览**：瀑布流、网格、列表，支持深色模式与手机抽屉导航。
- **部署**：Go 单文件嵌入网页，SQLite 管理账号、作品、原图和缩略图。无需 Docker、Node.js、外部数据库或服务器端 Go 环境。

## 一键安装

适用于使用 systemd 的 Debian / Ubuntu（Linux x86_64、ARM64）。在 **VPS 的 root 终端**（例如 1Panel 终端）执行：

```bash
curl -fsSL https://github.com/moyuhai223/prompt-gallery/releases/latest/download/install.sh | bash
```

脚本会识别 CPU、下载固定版本的安装包、校验 SHA256、创建专用系统用户和开机自启服务。请按提示设置管理员账号和密码，**无默认密码**。已有安装不会被覆盖。管理端口只监听 `127.0.0.1:8899`，不要在防火墙放行 8899。若不想直接执行网络脚本，可以先下载到空目录，阅读后再运行：

```bash
curl -fSL https://github.com/moyuhai223/prompt-gallery/releases/latest/download/install.sh -o install.sh
less install.sh
bash install.sh --check  # 只下载、校验，不安装
bash install.sh
```

**离线安装**：在 [Releases](https://github.com/moyuhai223/prompt-gallery/releases/latest) 下载 `prompt-install.sh`（含两种架构），核对 SHA256SUMS.txt，上传到 `/root/`，执行 `bash /root/prompt-install.sh`。需预装 Bash、coreutils、util-linux、iproute2、curl、tar、gzip、useradd 和 nologin。

```bash
curl -fsS http://127.0.0.1:8899/healthz   # 正常返回 prompt-ready
systemctl status prompt --no-pager
journalctl -u prompt -n 50 --no-pager
```

## 1Panel 与 HTTPS

1. 将子域名解析到 VPS。1Panel → 网站 → 创建网站 → 反向代理，目标填写 `http://127.0.0.1:8899`，不要设子路径。此地址要求 OpenResty 可访问宿主机回环。
2. 启用有效的 SSL 证书与强制 HTTPS，关闭代理缓存。登录使用 Secure Cookie，公网明文 HTTP 无法登录。代理请求体建议设置为 32 MB 或更大；请对登录、上传设置合理限速。
3. 通过域名登录，左下角「…」管理账号和密码。每件作品最多 20 张图片，单张不超过 30 MB、2400 万像素、单边 16384 像素；支持 JPEG、PNG、WebP、GIF。

## 更新和备份

```bash
# 从最新发行版更新，更新前会先备份
curl -fsSL https://github.com/moyuhai223/prompt-gallery/releases/latest/download/install.sh | bash -s -- --update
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
go vet ./...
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
