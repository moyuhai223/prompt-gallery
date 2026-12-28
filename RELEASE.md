# 发布与安装验签

## 渠道与签发（v2.9.2 起）

- 正式版标签为 `vX.Y.Z`，发布时不勾选预发布。测试版标签为 `vX.Y.Z-rc.N`（N 从 1 开始），必须标记为 **Pre-release**，不要设为 Latest。标签、`updates.go`、`index.html` 和 `install.sh` 使用相同的版本号。测试版与正式版分别构建、分别签发，不能复用旧签名。
- 两个渠道使用相同的已核对公钥、独立离线签发和验签流程。先上传并核对下文所列的 9 个附件，再公开发布。草稿、标签与发布类型不符、无效版本均不参与选择；最新候选附件不完整时应修复该发布，不能改用旧包。若已经发布同版本号或更高的正式版，旧 RC 不再作为网页或显式测试渠道的升级目标。
- 网页预检只查看附件元数据；启动后系统服务重新选择并核对确认的具体版本，验签清单并校验引导脚本，再校验归档。不得以元数据、构建成功或测试签名代替正式签发。

## 用户：先确认信任来源

1. 确认计划安装的版本。通过已验证的独立渠道取得发行公钥 `release-public.pem` 或其准确的 PEM 文件 SHA-256。`sha256sum release-public.pem` 可核对文件。来自同一下载页的公钥、摘要或说明本身不能建立信任。公钥丢失或变更时停止，先由维护者通过可信渠道确认。
2. 把同一版本的 `SHA256SUMS.txt`、`SHA256SUMS.txt.sig` 和需要的脚本放入受信任用户专用的空目录。使用预先信任的 `tools/verify-release.sh`，不运行从未校验的包中取出的工具。可用 `online` 校验在线脚本、`offline` 校验离线脚本，或 `all` 校验两个脚本、两个归档及归档签名。**校验失败即停止。**

```bash
bash /trusted/verify-release.sh /trusted/release-public.pem . offline &&
bash ./prompt-install.sh --check
```

没有可信的工具时，可只用系统命令校验离线脚本（在线版改为 `install.sh`）：

```bash
set -euo pipefail
file=prompt-install.sh
openssl dgst -sha256 -verify /trusted/release-public.pem -signature SHA256SUMS.txt.sig SHA256SUMS.txt
sum=$(sha256sum < "$file" | cut -d ' ' -f1)
grep -Fxq "$sum  $file" SHA256SUMS.txt
bash "./$file" --check
```

3. 核对显示版本。确认已做好可恢复备份，再加 `--update` 固定升级；没有已装版本时不加选项安装。脚本在解压前验证归档签名。`--check` 不是对下载脚本本身的认证，因此不能省略上面的首次验证。v2.9.0 以前的已装管理脚本没有可信公钥，首次迁移也须先按以上步骤。不要通过 `curl | bash` 安装或更换信任根。
4. 后续 `bash /opt/prompt/manage.sh --update latest` 仍按已装渠道选择版本。管理脚本用已安装的公钥检查签名清单，确认清单中的脚本摘要同时匹配发布信息和下载内容，并核对版本。新脚本再校验归档和文件摘要。失败时中止，不覆盖程序。签名不保证线上发布列表完整或最新。

## 维护者：复用已登记的发行密钥（推荐）

**构建机**：从已经审核过的源码构建，公钥和 `PIN` 必须来自独立可信渠道。命令不会上传或发布。双架构程序、说明和管理脚本均在待签归档中；先审核并复现构建，再交付工具 ZIP，另行传递整个工具包的 SHA-256。包内脚本不能证明自身可信。

```bash
python3 tools/package.py dist --public-key /trusted/release-public.pem
python3 tools/make-signing-kit.py dist offline-signer.zip --pin "$PIN"
```

**签发机**：核对 ZIP 摘要，使用原签发电脑，断网后解压到非同步目录。Windows 需 Python 3.10–3.14（含 Tk）和受信任的 Git for Windows。双击 `START.cmd`，核对发行版本与公钥指纹，输入一次原口令并选择签发。仅使用原有的本地加密私钥；口令经标准输入传给 OpenSSL，不保存在参数、文件或环境变量里。签发脚本不联网、不尝试生成新密钥、不覆盖现有回传包，无需把私钥放到工作目录。只回传 `RETURN-v版本.zip`，其中是公钥、清单和三份签名。`START.cmd --check` 仅校验工具内容，终端模式为 `python -I -B -X utf8 sign_offline.py --terminal`。

**构建机复核**：将回传 ZIP 文件路径设为 `RETURN_ZIP`。在独立、干净的源码副本中用相同可信公钥重新构建，执行以下命令。核验公钥、双架构签名、实际重建的安装器和清单，一致后才更新源码中的 `install.sh`。在冻结源码和正式发布前，须核对两个安装器、两个归档、三份签名、公钥和清单共 9 个发行附件。

```bash
python3 tools/sign-release.py dist --return-zip "$RETURN_ZIP"
bash tools/verify-release.sh /trusted/release-public.pem dist all
bash dist/prompt-install.sh --check amd64
bash dist/prompt-install.sh --check arm64
```

以下生成新密钥步骤仅用于新项目首次建立信任，不适用于已有发行密钥的例行升级。

## 维护者：分离构建与签发

正式私钥必须由维护者在隔离设备上生成并加密保管，建议 RSA 3072 位或以上。不要把私钥、口令放进工作区、云同步盘、CI 日志、命令行参数、聊天或发行附件。下面以预先创建且受限的 `/secure` 和 `/trusted` 目录为例。在离线签发机通过交互提示输入口令，私钥只生成一次，后续复用。

```bash
umask 077
openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:3072 -aes-256-cbc -out /secure/release-private.pem
openssl pkey -in /secure/release-private.pem -pubout -out /trusted/release-public.pem
sha256sum /trusted/release-public.pem
```

构建机只需要公钥。先审查源码、测试、确认版本与构建机工具链，再构建：

```bash
python3 tools/package.py dist --public-key /trusted/release-public.pem
```

把归档与公钥移到签发机，使用独立审核的同版本源码和工具。确认公钥、归档、版本及内容与复现构建一致后再签发。私钥文件路径必须位于仓库和发行目录之外。以下命令不上传任何文件。

```bash
python3 tools/sign-release.py dist --key /secure/release-private.pem
bash tools/verify-release.sh /trusted/release-public.pem dist all
bash dist/prompt-install.sh --check amd64
bash dist/prompt-install.sh --check arm64
```

签发只更新经过验证的引导脚本、签名和发行目录。若要复核现有签名，不使用私钥：在独立源码副本 `python3 tools/package.py rebuild --public-key /trusted/release-public.pem` 后运行 `python3 tools/sign-release.py rebuild --reuse dist` 并逐项比较文件。签发失败时不要使用残留附件。仅发布两份脚本、两个 `.tar.gz` 归档及各自的 `.sig`、清单、清单签名和公钥；不要上传未打包的二进制文件、任何私钥、本地配置或演练包。公钥指纹必须另外发布。

换钥：新公钥不能仅靠未验证下载替换旧公钥。用旧钥签发经审核的过渡版本并独立通知新指纹，或暂停自动更新，用户重新从独立渠道验证新钥并手工升级。若怀疑私钥泄露，立即暂停相关发布与自动升级，不能仅依赖原钥签名建立新信任。
