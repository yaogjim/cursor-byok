# GUI 隔离网络逃逸根因分析（WS-A）

- 日期：2026-12-10；活动任务：`subagent-runtime-stability-20261209`（沿用）。
- 范围：只读分析 + 本地受控探针；未再次启动 Cursor GUI；未访问真实外部服务；未修改产品代码、真实配置、系统防火墙/pf/网络设置；未登录；未 commit/push；未重启 PID 3597/1365。
- 结论：**主因是系统代理 + profile 的 localhost 全端口放行**。GUI 的网络栈把 `api2.cursor.sh` 等目标解析为系统代理 `127.0.0.1:7890`（ClashX），而 `profile.sb` 的 `(allow network-outbound (remote ip "localhost:*"))` 允许该连接；ClashX 在 `sandbox-exec` 之外完成真实外联。规则顺序/`(allow default)`、进程未继承、`--no-sandbox` 均不是主因；XPC 绕过未证实，且不是解释现有成功请求所必需。

## 1. 原始事实（已保存证据）

**profile.sb（SHA-256 `1235310e…af365`）关键规则**：

```text
2  (allow default)
9  (deny network-outbound)
10 (allow network-outbound (remote ip "localhost:*"))
11 (allow network-outbound (literal "/private/var/run/mDNSResponder"))
```

**运行时系统代理**（`scutil --proxy`，只读）：

```text
HTTPEnable=1  HTTPProxy=127.0.0.1   HTTPPort=7890
HTTPSEnable=1 HTTPSProxy=127.0.0.1  HTTPSPort=7890
SOCKSEnable=1 SOCKSProxy=127.0.0.1  SOCKSPort=7890
```

ClashX 监听 `127.0.0.1:7890`（`lsof`：PID 877）。ClashX 是独立于 GUI 的既有进程，不受本轮 `sandbox-exec` profile 约束。

**GUI 实际走代理（已证实）**：隔离 `user-data2/logs/20261210T032804/window1_wb0/exthost/exthost.log`：

```text
390  ProxyResolver#resolveProxy https://api2.cursor.sh PROXY 127.0.0.1:7890
393-422 (cached) https://api2.cursor.sh/... PROXY 127.0.0.1:7890
453-457 ProxyResolver#net.connect [{"host":"127.0.0.1","port":7890}]
483  ProxyResolver#resolveProxy https://api.origin.cursor.com/... PROXY 127.0.0.1:7890
```

同目录 `anysphere.cursor-always-local/Cursor Always Local...log`：

```text
[Http2ProxyRouter] HTTP/2 to https://api2.cursor.sh tunnels through proxy http://127.0.0.1:7890
[Http2ProxyRouter] HTTP/2 to https://api3.cursor.sh tunnels through proxy http://127.0.0.1:7890
```

**越界请求（已保存）**：`logs/network-summary.log` 记录 1 次 `api2.cursor.sh/extensions-control` GET 200、4 次 `marketplace.cursorapi.com` GET 200。`logs/cp-mock.log` 只有本轮自己的 `/healthz`，GUI 到本地 mock 的请求为 0。

**沙盒仍生效（已证实）**：统一日志（`/usr/bin/log show`，2026-12-10 03:28:45）：

```text
Sandbox: Cursor Helper(38187) deny(1) network-outbound remote:*:443
（5 duplicate reports）
```

说明至少一个 GUI helper 的直连 443 被 profile 拒绝；外层 `sandbox-exec` 对子进程生效。

**本机 TUN**：`utun5` 地址 `198.18.0.1`，路由表存在 `1/198.18.0.1`、`2/7 198.18.0.1`、`4/6 198.18.0.1` 等 ClashX fake-ip/TUN 路由。无沙盒探针连接 `192.0.2.1:80` 返回 `local=198.18.0.1 peer=192.0.2.1:80`，即连接被 TUN 在本机接受，**不能据此声称真实外联成功**；沙盒下同一连接返回 EPERM。

## 2. 规则匹配语义（问题 1）

**手册依据**：`man sandbox` 只规定“新进程继承父进程的 sandbox”“限制在获取 OS 资源时执行；已打开的文件描述符可继续使用”，未给出规则优先级。`man sandbox-exec` 标注该命令已废弃。因此不能只凭手册断言顺序语义，需用探针核实。

**探针（同一台机、保留地址，未访问真实服务）**：

| # | profile | 目标 | 结果 |
|---|---|---|---|
| 1 | 无 sandbox | `127.0.0.1:7890` | OK（ClashX 监听） |
| 2 | 无 sandbox | `192.0.2.1:80` | OK，`local=198.18.0.1`（TUN 本机接受，非真实外联） |
| 3 | `profile.sb` | `127.0.0.1:7890` | OK（localhost:* 放行） |
| 4 | `profile.sb` | `192.0.2.1:80` | `ERR errno=1 Operation not permitted` |
| 5 | `deny network-outbound` 在前、`allow default` 在后 | `192.0.2.1:80` | EPERM（顺序反转仍拒绝） |
| 6 | `deny default` + 仅 `localhost:18390` | `127.0.0.1:18390` | `Connection refused`（socket 被允许，无监听） |
| 7 | 同上 | `127.0.0.1:7890` | EPERM（端口不在白名单） |
| 8 | 同上 | `192.0.2.1:80` | EPERM |
| 9 | 同上，Python 子进程 | `192.0.2.1:80` | EPERM（子进程继承） |
| 10 | 仅 `localhost:7890` | `127.0.0.1:7890` / `127.0.0.1:18390` | OK / EPERM |

**结论**：

- **已证实**：`(allow default)` 不覆盖 `(deny network-outbound)`；把 `allow default` 放到 deny 之后仍然拒绝。规则顺序不是逃逸原因。
- **已证实**：`(allow network-outbound (remote ip "localhost:*"))` 精确放行了 `127.0.0.1:7890`。这是成功外联的直接放行规则。
- **已证实**：`deny default` + 仅具体 localhost 端口可实现端口级 fail-closed；未列出的 localhost 端口与其他 IP 均被拒。
- **未证实**：Apple Sandbox 的完整规则优先级算法（手册未写）；本结论只覆盖上述实测组合。

## 3. 外联由哪个进程发出（问题 2）

| 对象 | 已证实事实 | 判定 |
|---|---|---|
| extension host（PID 38246，`gui2.out:381-382`） | `exthost.log` 的 `ProxyResolver#resolveProxy` 把 `api2.cursor.sh`/`api3.cursor.sh`/`api.origin.cursor.com` 解析为 `PROXY 127.0.0.1:7890`，并 `net.connect host=127.0.0.1 port=7890`；`Cursor Always Local` 扩展日志明确 HTTP/2 经该代理隧道 | **extension host 的实际网络经 127.0.0.1:7890** |
| 主进程（PID 38181） | `network-summary.log` 的 `extensions-control`/marketplace 请求成功；主进程日志没有对应的 `resolveProxy` 行；无主进程 deny 记录 | 推断为主进程扩展管理发出并读取系统代理；**进程归属与代理路径未直接记录，未证实** |
| `Cursor Helper(38187)` | 统一日志 `deny(1) network-outbound remote:*:443` | 具体子类型（renderer/GPU/network service）未保存 `ps` 快照，**未证实**；但可证 helper 继承 sandbox |
| launchd/XPC helper | 没有找到成功的 XPC 网络代理证据 | **未证实**；Electron/Chromium 默认使用自有网络栈，XPC 不是解释现有成功请求的必要假设 |

**继承关系**：`man sandbox` 明确“新进程继承父进程的 sandbox”；探针 #9 用 Python 子进程复验了继承（子进程直连 TEST-NET 被 EPERM）；统一日志的 helper deny 进一步证明 GUI 子进程在 profile 内。没有发现“子进程脱离 profile”的证据。

**为什么总体仍能外联**：不是进程不受限，而是 **extension host（及按系统代理配置工作的其他网络栈）把真实目标交给本地代理**。sandbox 看到的连接目标是 `127.0.0.1:7890`，命中 allow 规则；真实外联由 ClashX 在沙盒外完成。

## 4. 为什么 curl 有效、Electron/Chromium 无效（问题 3）

候选逐项判定：

| 候选 | 判定 | 依据 |
|---|---|---|
| 规则顺序 / `(allow default)` 覆盖 deny | **排除** | 探针 #4/#5：同一 profile 与顺序反转均 EPERM |
| 进程未继承 sandbox | **排除为主因** | 子进程探针 #9；`Cursor Helper(38187)` deny 日志 |
| `--no-sandbox` 导致外层失效 | **排除为主因** | 外层 `sandbox-exec` 仍产生 deny；`--no-sandbox` 仅关闭 Chromium 内部 sandbox（`main.log` args `sandbox:false`） |
| 系统代理（127.0.0.1:7890） | **确认，主因** | `scutil --proxy` + `ProxyResolver` + `net.connect` + `localhost:*` 放行 + ClashX 沙盒外运行 |
| XPC/networkd 绕过 | **未证实** | 没有成功 XPC 路径证据；helper 直连仍被 socket 层拒绝；Electron/Chromium 默认自有网络栈 |
| Chromium network service 独立进程 | **未证实** | 未保存进程树；现有成功请求已由 extension host 的代理路径解释 |

**机制差异**：`curl` 默认不读取 macOS 系统代理，直接连接目标 IP；目标 `192.0.2.1` 不匹配 `localhost:*`，被 `deny network-outbound` 拒绝。Electron/VS Code 的 `ProxyResolver` 读取系统代理，把 HTTPS 目标表示为 `127.0.0.1:7890` 的 CONNECT；该 socket 目标命中 `localhost:*`，被允许。随后 ClashX（非 sandbox 子进程）完成真实 DNS/连接。因此 curl 的失败不能外推到 Electron。

**附带事实**：本机 ClashX 同时开启 TUN（`utun5` 198.18.0.1、`1/198.18.0.1` 等路由）。TUN 会在本机接受直连流量（无沙盒探针 #2 的 `local=198.18.0.1`），但 sandbox 的 `network-outbound` 在 connect 时按目标 IP 拒绝，TUN 不能解释沙盒下的成功外联；成功外联仍由 localhost 代理路径解释。

## 5. 隔离方案候选（问题 4）

### 方案 A：fail-closed profile + **具体端口白名单**（已本地验证网络语义）

原 profile 的错误不是 `(allow default)`，而是 `localhost:*` 把系统代理端口也放行。修正方向：

```text
(version 1)
(deny default)
; file/process 最小允许（对 GUI 的完整集合尚未验证，见缺口）
(allow file-read*)
(allow process*)
(allow sysctl-read)
(allow mach-lookup)
; 只允许隔离 Host/mock 的具体端口，禁止 localhost:*
(allow network-outbound (remote ip "localhost:18390"))
```

验证结果（Python 与 Go 两种探针一致）：

| 目标 | 结果 |
|---|---|
| `127.0.0.1:18390` | `Connection refused`（socket 允许，端口无监听） |
| `127.0.0.1:7890` | EPERM（系统代理端口被拒） |
| `192.0.2.1:80` | EPERM |
| 子进程 `192.0.2.1:80` | EPERM |

**限制与待验证**：

- 该 profile 对 GUI 的 file/process 兼容性未验证（按要求未启动 GUI）。需要先用非 Cursor 的 Electron/Node/Go 探针迭代收集 `sandbox-exec` 拒绝，再逐步收紧；不能直接把“探针可运行”当成 GUI 可启动。
- 原 profile 还允许 `mDNSResponder`；若要求外部 DNS 0 次，fail-closed profile 不应放行它，或用 `/etc/hosts`/自定义 resolver 把隔离域名固定到 127.0.0.1。GUI 对 DNS 的实际依赖未验证。
- 建议同时加 `--no-proxy-server`/`--proxy-server=direct://` 作为第二道保险，但工作台/扩展是否全部遵守该参数未验证；主保险仍是“端口白名单拒绝 7890”。

### 方案 B：独立 macOS 用户 + pf 按 UID 阻断（只设计，未执行）

`man pf.conf`（1024-1055 行）明确 `user <user>` 只匹配该用户拥有的 socket（出站连接取打开 socket 的有效 UID；setuid 场景取 socket 创建时的凭据）。规则示意：

```text
# anchor "cursor-isolation"
pass out quick proto tcp from any to 127.0.0.1 port { 18390 } user _cursoriso
block drop out quick proto { tcp, udp } from any to any user _cursoriso
```

要点：

- `pass` 必须在 `block quick` 之前；只放行隔离 Host/mock 的具体端口，其余（含 7890、真实 IP、DNS）全部阻断。
- 需要创建专用用户、配置 anchor、`pfctl -f` 加载，均需 root/系统持久改动，**本轮未执行**。
- 缺口：系统 XPC 服务以其他 UID 代发请求时不受该规则约束（XPC 网络绕过未被本方案覆盖）；TUN 接口（`utun5`）上的规则与 `route-to` 语义需单独验证；独立用户的系统代理配置是否与主用户隔离未验证。

### 方案 C：VM/独立网络命名空间（只设计，未执行）

- macOS 没有 Linux `network namespace`；`sandbox-exec` 不是网络命名空间。可行的是完整 macOS VM（UTM/VirtualBuddy/Apple Virtualization）或远程隔离机。
- 本机未发现 `lima`/`colima`/`qemu-system-aarch64`；`docker` 存在但只能运行 Linux 容器，不能承载 Cursor macOS GUI。
- 设计：VM 使用 host-only/内部网络，仅允许访问宿主 mock 的具体端口；VM 内不配置真实外网/DNS；宿主侧对 VM 网卡抓包，要求外部流量 0。未执行。

### 方案 D：本地 MITM + 全量请求拦截（策略逻辑已验证，接线未执行）

最小本地代理探针（127.0.0.1:18444，白名单仅 `127.0.0.1:18390`）：

| CONNECT 目标 | 响应 |
|---|---|
| `192.0.2.1:443` | `403 Forbidden` |
| `127.0.0.1:7890` | `403 Forbidden`（默认拒绝本地代理端口） |
| `127.0.0.1:18390` | `502 Bad Gateway`（白名单，但无上游服务） |

说明“未知请求 fail-closed”的策略逻辑可行。缺口：

- 必须让 GUI 的**所有**网络栈走该 MITM（系统代理替换、`--proxy-server`、扩展 host 的 `ProxyResolver` 都读同一配置）；替换系统代理属于系统级改动，本轮未执行。
- TUN/直连可能绕过 MITM，因此 MITM 不能作为唯一隔离；应与方案 A/B/C 组合，作为观测与请求白名单层。

**推荐组合**：方案 A（端口白名单 fail-closed）+ 方案 B 或 C（强隔离）；方案 D 作为观测/兜底层。任何单一方案都要先通过下一节门禁。

## 6. 再次运行 GUI 前的客观门禁（问题 5）

**启动前**：

1. 确认系统代理不再是真实出口：`scutil --proxy` 不得指向 7890/真实代理；优先在独立用户或 VM 内启动，且该环境无系统代理配置。
2. profile 使用 `deny default`，只允许隔离 Host/mock 的具体 localhost 端口；**禁止 `localhost:*`**；禁止 `mDNSResponder`，除非已用本地 hosts/resolver 证明不会发真实 DNS。
3. 记录启动前基线：真实配置哈希、PID 3597/1365、真实 user-data 路径、代理进程 PID/端口、隔离目录。

**运行中（必须覆盖完整进程树）**：

- 用宿主侧 `tcpdump`/pf 日志同时过滤主进程、helper、utility、extension host 的 PID（不能只抓主进程）；允许目标仅 `127.0.0.1:<白名单端口>` 与隔离网段。
- 单独统计 DNS（UDP/TCP 53、853、DoH 目标）；出现真实域名解析即失败。
- 禁止任何到 7890 或其他本地代理端口的连接；出现即失败。
- 对照本地 mock 计数：GUI 预期请求必须全部到达 mock；mock 0 请求不能算通过。
- 记录 sandbox deny 事件（`/usr/bin/log show` 的 `Sandbox: ... deny(1) network-outbound`）与允许 trace（如启用 `(trace ...)`）。

**失败与停止**：

- 任何非白名单出站（TCP/UDP/QUIC）、任何真实 DNS、任何代理端口连接、任何未知目标 = 立即停止；kill 整个进程树，保留日志，标记 `BLOCKED`，不进入功能验收。
- 失败记录只写：时间、PID/进程名、协议、目标（可用固定枚举/保留地址）、是否被 sandbox 拒绝；不记录正文、header、cookie、token。
- 不能用 `curl`/Node/Go 探针的成功外推 GUI：探针只证明规则语义；GUI 必须用同一进程树的实际网络观测证明 0 次外部连接。

## 7. 仍未证实与缺口

- **主进程请求归属**：`extensions-control`/marketplace 的具体发出进程与代理路径没有保留 netlog 的进程信息；当前只能推断主进程扩展管理读系统代理。
- **helper 子类型**：`Cursor Helper(38187)` 无 `ps` 快照，不能断言是 renderer、GPU 还是 network service。
- **XPC/networkd**：未找到成功 XPC 网络路径，但也未完全证伪；需要保存进程树/统一日志后再判。
- **fail-closed profile 的 GUI 兼容性**：file/process/mach/DNS 的最小集合未验证；本轮只验证网络语义。
- **方案 B/C/D**：均未执行（需 sudo、VM、系统代理替换或系统持久改动）。
- **ClashX 03:28 代理日志**：当前 ClashX 日志从 14:30 开始，03:28 的代理连接日志已轮转；运行时代理路径由 `exthost.log` 的 `resolveProxy`/`net.connect` 直接证明，ClashX 出网由系统代理配置与其监听端口证明。
- 未读取/输出真实会话正文、Blob 内容、cookie、token；未再次启动 Cursor GUI。

## 8. 探针命令与结果（摘要）

环境：macOS 14.6.1（本机），`sandbox-exec`；探针目录 `/tmp/ws-a-netprobe.3rVdNu`（本轮创建，结束后删除）。目标只用 `127.0.0.1` 与 TEST-NET `192.0.2.1`，未访问真实外部服务。

```text
# profile.sb 下
sandbox-exec -f profile.sb python3 -I probe.py 127.0.0.1 7890   -> OK
sandbox-exec -f profile.sb python3 -I probe.py 192.0.2.1 80     -> EPERM
# 顺序反转 profile（deny network-outbound; allow default）
sandbox-exec -f order-deny-first.sb python3 -I probe.py 192.0.2.1 80 -> EPERM
# fail-closed + 仅 localhost:18390
sandbox-exec -f only-18390.sb python3 -I probe.py 127.0.0.1 18390 -> Connection refused
sandbox-exec -f only-18390.sb python3 -I probe.py 127.0.0.1 7890  -> EPERM
sandbox-exec -f only-18390.sb python3 -I probe.py 192.0.2.1 80    -> EPERM
sandbox-exec -f only-18390.sb python3 -I probe.py 192.0.2.1 80 spawn -> PARENT EPERM; CHILD EPERM
# Go 探针复验
sandbox-exec -f only-18390.sb ./probe 127.0.0.1 18390 -> connection refused
sandbox-exec -f only-18390.sb ./probe 127.0.0.1 7890  -> operation not permitted
sandbox-exec -f only-18390.sb ./probe 192.0.2.1 80    -> operation not permitted
./probe 192.0.2.1 80 -> OK local=198.18.0.1 peer=192.0.2.1:80（TUN 本机接受）
# 最小 MITM 策略
CONNECT 192.0.2.1:443    -> 403
CONNECT 127.0.0.1:7890   -> 403
CONNECT 127.0.0.1:18390  -> 502
```

关键观察：`deny network-outbound` 对直连外部有效；唯一被放行并导致真实外联的路径是 `127.0.0.1:7890` 系统代理。`localhost:*` 是必须移除的放行规则。

退出码说明：Python 探针捕获 `OSError` 后按脚本逻辑退出 0（拒绝/允许由输出中的 `OK`/`ERR errno=…` 判定）；Go 探针成功 exit 0、失败 exit 1；`sandbox-exec` 返回被启动命令的退出码。MITM 探针客户端正常退出 0，代理进程由本轮 kill，无残留。

## 9. 改动文件

- 仅新增本文件 `docs/features/subagent-runtime-stability/evidence/gui-isolation-network-root-cause.md`。
- 未修改产品代码、测试、真实配置、系统网络/pf/防火墙；未 commit/push；未重启 PID 3597/1365；未再次启动 Cursor GUI。
- 本轮临时探针目录 `/tmp/ws-a-netprobe.3rVdNu` 已删除。
