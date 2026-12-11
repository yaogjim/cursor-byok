# GUI 端点改写与认证失败根因分析

- 日期：2026-12-10
- 对象：Cursor 3.29.15（`product.json` version `3.29.15`，commit `86776fcb`）
- 本机 BYOK：2.1.0（现有进程 PID 1365）
- 任务性质：只读静态 bundle / 既有隔离日志 / 本机只读哈希分析
- 安全边界：未启动 GUI、未访问真实网络/模型、未登录、未复制真实认证、未修改任何产品代码/配置/证书/系统代理、未 commit/push；现有 Cursor PID 3597 与 BYOK PID 1365 未触碰
- 证据性质：**本文所有 bundle offset 都是静态字符串锚点，不是运行证据**；运行证据只在“已核实-日志”或“已核实-哈希”标注处出现

事实分级标记：

- `[静态]`：应用包内已核实的字符串/构造点
- `[日志]`：既有隔离运行日志中已核实的事实
- `[哈希]`：本机只读哈希/计数核实
- `[推断]`：由静态或日志证据推出的结论，尚未运行验证
- `[未知]`：当前证据不足，需下一步验证

---

## 0. 结论摘要

1. **`CURSOR_API_ENDPOINT` 不是工作台 Composer 的端点开关。** 它只被 agent-host、agent-host daemon、molten engine 读取；`out/main.js`、`workbench.desktop.main.js`、`extensionHostProcess.js`、`cursor-always-local/dist/main.js` 中均为 0 命中 `[静态]`。上一轮把 mock 地址只放进 `CURSOR_API_ENDPOINT`，工作台不会读取，因此 mock 收到 0 是预期结果，不是 mock 故障。

2. **工作台可用的静态端点是 `--test-backend-url`。** 该 CLI 参数在非 orbit 构建中保留；`getEffectiveCredentials()` 会用它覆盖 `backendUrl`、`repoBackendUrl`、`agentBackendUrlNonPrivacy` 等全部后端 URL `[静态]`。但必须同时满足：
   - URL 使用 `http://localhost:PORT` 或 `http://lclhst.build:PORT`；`127.0.0.1` 不满足 `getAgentBackendUrls()` 的本地判断，会把 `agentBackendUrlNonPrivacy` 留在生产值 `https://agentn.api5.cursor.sh` `[静态]`；
   - 设置 `cursor.general.disableHttp2=true`。本地 Host 只实现 `RunSSE`/`BidiAppend`，没有 `AgentService/Run`；HTTP2/bidi 路径会回退到 extension host，并可能使用生产 `agentn`，且 `Run` 无本地处理器 `[静态]`。

3. **上一轮的认证失败是端点失败的 downstream。** 隔离 state DB 中 `cursorAuth/accessToken` 与 `cursorAuth/refreshToken` 与产品常量 `runtime.InjectAuthToken` **逐字节一致**（SHA-256 前缀 `e85f17f1cd9dac93`，长度 251）`[哈希]`。该 token 同时就是 `runtime.LocalRelayToken` `[静态]`。真实控制面拒绝该伪造 JWT，日志返回 `ERROR_NOT_LOGGED_IN` / Connect code 16 `[日志]`；具体主机未被上一轮日志记录，按端点链推断为真实 `api2`/`agentn` `[推断]`。如果请求到达本地 Host，`hasOfficialIdentity()` 会因 token 等于 `LocalRelayToken` 判定为“本地中继身份”，不会按官方身份转发 `[静态]`。因此上一轮不是“token 形态不够”，而是**请求没有到达本地 Host/mock**（本地 mock 计数为 0；结合端点链推断走了真实 `api2`/`agentn`）`[推断]`。

4. **硬编码端点不受 `--test-backend-url` 影响。** `product.json` 的 `extensions-control` 固定指向 `https://api2.cursor.sh/extensions-control`，marketplace 固定指向 `https://marketplace.cursorapi.com/...` `[静态]`；上一轮已观测到 1 次 `api2/extensions-control` 和 4 次 marketplace 的真实 GET `[日志]`。任何 GUI 运行都必须先建立外部网络隔离；`sandbox-exec` 已被上一轮证明不能阻断 Electron/Chromium 的网络路径 `[日志]`。

5. **两个失败模式必须分开设计：**
   - **端点未改写**：请求到达真实 `api2`/`agentn`，本地 mock 为 0，真实服务端拒绝合成 token；
   - **本地身份不匹配**：端点已在本地，但 Bearer token 不等于 `LocalRelayToken`，本地 Host 会把它当“官方身份”，可能回源真实上游。
   上一轮同时具备“端点未改写”和“合成 token 被真实服务端拒绝”；后者的直接原因是前者。

---

## 1. Q1：`CURSOR_API_ENDPOINT` 在 3.29.15 各 bundle 中的读取位置与作用域

### 1.1 命中矩阵 `[静态]`

在 `/Applications/Cursor.app/Contents/Resources/app` 下按字面量搜索 `CURSOR_API_ENDPOINT`：

| 文件 | 命中数 | 性质 |
|---|---:|---|
| `out/main.js` | 0 | 主进程不读取 |
| `out/vs/workbench/workbench.desktop.main.js` | 0 | 工作台 renderer 不读取 |
| `out/vs/workbench/workbench.glass.main.js` | 0 | 工作台 renderer 不读取 |
| `out/vs/workbench/api/node/extensionHostProcess.js` | 0 | extension host 不读取 |
| `extensions/cursor-always-local/dist/main.js` | 0 | 内置 Composer 扩展不读取 |
| `extensions/cursor-agent-host/dist/main.js` | 1 | agent-host 读取 |
| `extensions/cursor-agent-host/dist/9220.js` | 1 | 把 endpoint 注入 daemon env |
| `extensions/cursor-agent-host/dist/agent-host-daemon/dist/bin/daemon.cjs` | 2 | daemon 读取 |
| `extensions/cursor-agent-host/dist/molten/dist/engine/engine.cjs` | 2 | molten engine 注入 daemon env |

### 1.2 读取点与优先级 `[静态]`

**agent-host `extensions/cursor-agent-host/dist/main.js`（`P` 构造函数，offset≈1139688）：**

```js
const e=(t)=>{ if(t) return t; return process.env.CURSOR_API_ENDPOINT || "https://api2.cursor.sh" }(t.backendUrl),
      r=t.agentBackendUrl ?? e;
this.creds={backendUrl:e, ..., agentBackendUrlNonPrivacy:{default:r}};
```

优先级：显式 `backendUrl` > `CURSOR_API_ENDPOINT` > `https://api2.cursor.sh`。

**agent-host daemon `.../bin/daemon.cjs`（`resolveBackendUrl`，offset≈10645253）：**

```js
resolveBackendUrl(override) {
  if (override) return override;
  const envEndpoint = process.env.CURSOR_API_ENDPOINT;
  if (envEndpoint) return envEndpoint;
  return DEFAULT_AGENT_HOST_API_ENDPOINT; // "https://api2.cursor.sh"
}
```

**molten engine `.../molten/dist/engine/engine.cjs`（offset≈5989766 / 8199799）：**

```js
// 注入 daemon env
{...env, CURSOR_API_ENDPOINT: e}
// daemon 启动脚本
CURSOR_API_ENDPOINT: t.apiEndpoint
```

### 1.3 作用域结论 `[推断]`

`CURSOR_API_ENDPOINT` 只作用于 **agent-host 运行时**（agent-host extension / daemon / molten engine），不作用于工作台 Composer 的 `AgentService` Connect transport。工作台 Composer 的调用链是 `AgentCompatService -> AgentClientService -> AgentService`（见 §2.1），没有经过 agent-host 的 `P` 构造函数；因此即使 agent-host 读取了该环境变量，也不会改变前台 Composer 的 base URL。上一轮工作台请求走默认 `cursorCreds`，所以 `CURSOR_API_ENDPOINT=http://127.0.0.1:18390` 对工作台无效。

### 1.4 为什么本地 mock 收到 0 `[日志]+[静态]`

上一轮事实 `[日志]`（见 `same-host-gui-fork.md`）：

- 隔离 GUI 使用独立 `--user-data-dir=/tmp/wsb-gui-fork-20261210/user-data2`、独立 `HOME`/`TMPDIR`；
- 本地 mock `cp_mock.py` 监听 `127.0.0.1:18390`，只通过 `CURSOR_API_ENDPOINT` 暴露；
- `cp_mock.log` 只有本轮自己的 `GET /healthz`，GUI 来源请求 0；
- 同时真实访问 `https://api2.cursor.sh/extensions-control` 1 次、`marketplace.cursorapi.com` 4 次；
- 隔离 `User/settings.json` 已设置 `cursor.general.disableHttp2: true` `[哈希]`（本轮复核文件内容）。

原因链 `[推断]`：

1. 工作台不读 `CURSOR_API_ENDPOINT`（1.1）；
2. 未传 `--test-backend-url`，`cursorCreds` 保持默认：
   - `backendUrl = aIt = https://api2.cursor.sh`
   - `agentBackendUrlNonPrivacy.default = QBi = https://agentn.api5.cursor.sh`
   - 构造函数启动时调用 `switchToProdServer()` 重置为上述生产值；
3. 未设置 `http.proxy` 指向 mock，mock 也不是 HTTPS MITM 代理；
4. 因此按静态端点链推断，工作台 Agent/Composer 请求走真实端点；mock 收到 0 与之一致。

### 1.5 仍硬编码/默认的真实端点 `[静态]`

**`product.json`（明确会真实请求，不受 `--test-backend-url` 影响）：**

| 字段 | 值 |
|---|---|
| `extensionsGallery.controlUrl` | `https://api2.cursor.sh/extensions-control` |
| `extensionsGallery.serviceUrl` | `https://marketplace.cursorapi.com/_apis/public/gallery` |
| `extensionsGallery.itemUrl` | `https://marketplace.cursorapi.com/items` |
| `extensionsGallery.resourceUrlTemplate` | `https://marketplace.cursorapi.com/{publisher}/{name}/{version}/{path}` |

`marketplace.cursorapi.com` 字面量数量：`out/main.js` 2 处、`workbench.desktop.main.js` 5 处、`cursor-always-local/dist/main.js` 0 处 `[静态]`。这些与 `product.json` 的 gallery 配置相互印证；具体请求由扩展管理/市场服务发出，本文未逐条追踪所有调用点。

**`out/main.js`：**

- `UM()`：非 orbit build 时返回 `https://api2.cursor.sh`，作为 `getBackendEndpoint()` 的默认值（offset≈577116）；
- `tNe` origin allowlist 含 `https://api2.cursor.sh` 与 `https://api.origin.cursor.com`（offset≈2386038）；
- `moltenCursorSessionLink` 使用 `testBackendUrl`，但默认 creds 仍是 `api2`（offset≈1894053）。

**`workbench.desktop.main.js`：**

- `aIt = "https://api2.cursor.sh"`、`QBi = "https://agentn.api5.cursor.sh"`（offset≈12963393/12963684）；
- 默认 `cursorCreds` 与 `switchToProdServer()` 写入上述生产值（offset≈12966060 / 14104974）。

**`cursor-always-local/dist/main.js`：**

- analytics 默认 URL 为 `https://api2.cursor.sh`（`_resolveAnalyticsUrl`，offset≈496834）；
- HTTP2 transport 会把 `api3/api4/*.gcpp/api5` 归一化为 `api2`（offset≈3726741）；
- websocket upgrade allowlist 含 `https://api2.cursor.sh` 与 `https://api.playground.cursor.sh`（offset≈3640561）。

分类：

- **确定会真实请求**：`product.json` 的 gallery/control；上一轮已实际观测到；
- **默认值/回退值**：`main.js` 的 `UM()`、workbench 的 `aIt/QBi`；可被 `--test-backend-url` 或 MITM 覆盖；
- **allowlist/归一化**：不是主动请求，但会把流量导向真实主机，不能当作“已本地化”。

### 1.6 硬编码端点与 MITM 白名单 `[静态]`

- `isWhitelistedRelayHost()` 只允许 `api2.cursor.sh`、`api3.cursor.sh` 和 `*.cursor.sh`；**不含 `marketplace.cursorapi.com`**（`internal/mitm/service.go:847-868`）。
- `ClassifyTraffic()` 只把 `agentservice/`、`bidiservice/`、`aiservice/`、`dashboardservice/` 等路径分类为可转发本地；`/extensions-control` 属于 `unknown`，MITM 会透明回源真实 `api2`（`internal/mitm/traffic_class.go:53-100`）。
- 因此即使使用现有 BYOK MITM，`extensions-control` 与 marketplace 仍会真实外联；这不是 `CURSOR_API_ENDPOINT` 能解决的问题。

---

## 2. Q2：工作台 Agent/Composer 的真实端点与认证链

### 2.1 Composer 调用链 `[静态]`

工作台 bundle 中的调用链：

```text
AgentCompatService.Tbp.executeTurn（offset≈15773848）
  -> agentClientService.run(...)
  -> AgentClientService（lGi，offset≈16093314）
       backendClient = Uy.createInstance({service: yqo = agent.v1.AgentService})
  -> SPo.run（offset≈12876356）
       -> client.run(...)   // AgentService.Run，BiDiStreaming
```

`AgentService` 描述符（offset≈15983046）：

```js
yqo = { typeName: "agent.v1.AgentService",
        methods: { run: {name:"Run", kind: BiDiStreaming},
                   runSSE: {name:"RunSSE", kind: ServerStreaming}, ... } }
```

`runRequest` 构造点（offset≈12883349）包含 `transcriptParentConversationId`（`AgentRunRequest` 字段 36），是本地 fork 相关字段。

### 2.2 两条 transport 路径 `[静态]`

**renderer 启动 Connect transport（`mO1` / `fO1`，offset≈37651438/37654685）：**

```js
function fO1(e,t,i){
  if (!(cO1.has(i) || dO1.has(t))) return ...;
  if (t === hO1 || uO1.has(i)) return e.bcProxyUrl;
  if (t === pO1) return e.originBackendUrl;
  return e.backendUrl;
}
```

- `dO1` 包含 `agent.v1.AgentService`，所以 `AgentService` 的 URL 解析结果是 `e.backendUrl`；
- `getCreds()`（offset≈37655148）把 `environmentService.testBackendUrl` 覆盖到 `backendUrl`；
- `mO1.r()` 只处理 `Unary` 与 `ServerStreaming`；`Run` 是 `BiDiStreaming`，不会由该 transport 处理，会回退到 extension host。

补充 `[静态]`：`cursorCredsService.getCredentials()` 直接返回 `getEffectiveCredentials()`（offset≈14109761），所以 renderer 与 extension host 通过 `getCredentials()`/`$getCursorCreds()` 读到的 `cursorCreds` 已经包含 `testBackendUrlOverride`；`$getCursorCreds()` 再覆盖一次 `backendUrl` 是冗余但一致的。

**extension host transport（`cursor-always-local/dist/main.js`）：**

- `AiConnectTransportHandler`（offset≈3774512）：

```js
const {backendUrl:c, agentBackendUrlNonPrivacy:g, ...} = this.cursorCreds;
const S = g.default || c;
const J = S && !u ? S : c;
this._backendTransport = this.transportFactory.createTransport({baseUrl:c, useHttp2:false, ...});
const B = this.bidiTransportFactory.createTransport({baseUrl:J, useHttp2:!u, ...});
```

- `u` 表示 HTTP2 被禁用（客户端设置 `cursor.general.disableHttp2=true` 或服务端强制）；
- `u=true` 时：bidi transport 的 baseUrl 回落到 `backendUrl`，且 `useHttp2=false`；
- `Zor.createTransport` 在 HTTP1 模式下使用 `Yor`；`Vur` 把 `Run` 映射到 `RunSSE`（offset≈3682185 / 3752152 / 3680254）；
- `isHttp2Disabled()` 读取 `cursor.general.disableHttp2`（offset≈4209895）。

### 2.3 端点结论 `[推断]`

| 配置 | Agent 请求实际路径 | 结果 |
|---|---|---|
| 无 `--test-backend-url`、无代理 | `backendUrl=api2`；`disableHttp2=false` 时 bidi 走 `agentn`，`true` 时走 `api2` | 真实控制面/Agent 后端，合成 token 被拒 |
| `--test-backend-url http://localhost:PORT`，`disableHttp2=true` | RunSSE 走 `backendUrl=localhost`；bidi 被映射为 RunSSE 并走 `backendUrl=localhost` | 可到本地 Host |
| `--test-backend-url http://127.0.0.1:PORT`，`disableHttp2=true` | RunSSE 走 `backendUrl=127.0.0.1`；bidi 因 `u=true` 也走 `backendUrl` | 可能可用，但 `agentBackendUrlNonPrivacy` 仍是生产 `agentn`，其他调用方可能漏到真实端点；不建议 |
| 任意 URL，`disableHttp2=false` | bidi 使用 `agentBackendUrlNonPrivacy.default`（默认 `agentn`） | 即使 backendUrl 本地，也可能真实外联；且 Host 无 `Run` 路由 |

### 2.4 认证链 `[静态]`

- `isAuthenticated()`（offset≈36077904）：只检查 `accessToken()` 与 `refreshToken()` 是否存在，不校验 JWT 签名、不校验账号状态。
- `getAccessToken()`（offset≈36084102）：解析 JWT 的 `exp`；过期才触发 refresh；不校验签名。
- `setCommonHeaders` 添加 checksum；transport 添加 `Authorization: Bearer <token>`。
- 真实 `api2`/`agentn` 服务端会校验 token 与账号状态；上一轮日志显示真实控制面返回 `ERROR_NOT_LOGGED_IN`（Connect code 16）`[日志]`。
- 本地 Host `hasOfficialIdentity()`（`internal/backend/server/upstream/client.go:369-390`）：任何 Bearer token，除非等于 `LocalRelayToken`，都被视为 official；`LocalRelayToken = InjectAuthToken`（`internal/runtime/defaults.go:6-9`）。
- `DecideAgentDestination()`（`internal/backend/server/upstream/agent_route.go:46-54`）：本地模型 -> local；official identity -> official；其余 -> local。

### 2.5 合成 `cursorAuth/*` 为什么不足 `[静态]+[哈希]+[日志]`

合成 `cursorAuth/accessToken`、`cursorAuth/refreshToken` 能满足：

- `isAuthenticated()` 的存在性检查；
- UI 显示“已登录”；
- `getAccessToken()` 的 JWT 解析（必须是格式正确、未过期的 JWT）。

但它不能满足：

- 真实 `api2`/`agentn` 的签名与账号校验；真实服务端会返回 `ERROR_NOT_LOGGED_IN`；
- 本地 Host 的“本地中继身份”判断，除非 token **恰好等于** `runtime.InjectAuthToken`（即 `LocalRelayToken`）。

上一轮 `[哈希]`：

- 隔离 state DB 的 `accessToken`、`refreshToken` 均与 `runtime.InjectAuthToken` 逐字节一致；
- SHA-256 前缀 `e85f17f1cd9dac93`，长度 251；
- 因此上一轮 token 形态对本地 Host 是正确的；失败原因指向请求到达了真实 `api2`（本地 mock 计数 0，端点链未改写）`[推断]`。

补充接线点 `[静态]`：工作台还提供 `--override-cursor-auth-token` CLI 参数（`environmentService.overrideCursorAuthToken`），`heldAccessToken()` 会优先返回该值（offset≈36008849/36015874）。它可用于把 `runtime.InjectAuthToken` 作为 access token 注入，避免把 access token 写入 state DB；但 `refreshToken()` 仍从 `cursorAuth/refreshToken` 读取，`isAuthenticated()` 仍要求 access/refresh 同时存在。因此隔离配方仍需在隔离 state DB 中放置合成 refresh token，或同时使用 state DB 注入。该参数本轮未做运行验证。

`composer.log` 关键日志 `[日志]`：

- `submitChat` 后 `UsageDataService`：`Plan info fetch failed`、`Failed to fetch current period usage`；
- `Error renaming composer on first message`；
- `[composer] Error in AI response: ... ConnectError ... ERROR_NOT_LOGGED_IN`；
- 固定关键词按行计数：`ERROR_NOT_LOGGED_IN` 5 行、`Authentication error` 5 行、`ConnectError` 5 行；
- 日志中没有 `RunSSE`/`BidiAppend`/`AgentService`/`api2.cursor.sh` 等路径字段，因此**不能用该日志证明 Agent 请求的具体主机**；但本地 mock 计数为 0，结合 1.4 的端点静态分析，可推断请求未到本地 Host。

### 2.6 “端点未改写”与“认证失败”的区分

| 失败模式 | 触发条件 | 可观测现象 | 上一轮是否存在 |
|---|---|---|---|
| E1 端点未改写 | 无 `--test-backend-url`、无代理、`CURSOR_API_ENDPOINT` 无效 | mock 0；真实 `api2`/`agentn` 请求（agent 主机未逐一捕获）；合成 token 被拒 | **是（主因）** |
| E2 本地身份不匹配 | 端点已本地，但 token ≠ `LocalRelayToken` | 本地 Host 视为 official，可能回源真实上游；或本地拒绝 | 否（token 精确等于 `InjectAuthToken`） |
| E3 本地无 `Run` 处理器 | 端点本地，`disableHttp2=false`，客户端走 bidi `Run` | 直连 Host 时 self-loop；MITM 时按 `X-Server-Upstream-URL` 回源真实 `api2` | 否（请求未到本地 Host） |

关键结论：**上一轮的 `Authentication error` 是 E1 的下游表现**；不能据此认为“只要换一个合成 token 就能解决”。正确的修复顺序是先把端点固定到本地，再确保 token 等于 `LocalRelayToken`，最后确保走 `RunSSE` 而不是 `Run`。

### 2.7 本地 Host 的路由缺口 `[静态]`

`internal/backend/host.go`：

- 注册了 `/aiserver.v1.BidiService/BidiAppend`（`legacyBidiAppendProcedure`，678-679/735-740）；
- 注册了 `/agent.v1.AgentService/RunSSE`（`legacyRunSSEProcedure`，678-679/741-746）；
- **没有注册 `/agent.v1.AgentService/Run`**；
- 未知路由由 `server.FallbackUpstream(...)` 处理，调用 `upstream.DirectAction` -> `handleDirect` -> `ForwardToUpstream`（`internal/backend/server/upstream/client.go:682-688`）；
- 直连 Host 时 `TargetURL` 来自 `ctx.Request.URL`（localhost 自身），存在自环风险；
- MITM 转发时 `TargetURL` 来自 `X-Server-Upstream-URL`（原始真实 URL），会回源真实 `api2`（`internal/backend/server/context.go:63`、`middleware.go:202`、`catalog.go:347-370`、`action.go:194-215`）。

因此 `disableHttp2` 是**安全必要条件**，不是性能选项。

---

## 3. Q3：本机现有 BYOK 如何让真实 GUI 正常工作

### 3.1 现有接线点 `[静态]`

| 环节 | 实现 |
|---|---|
| CA 文件 | `internal/client/cursor.go:16-67` `EnsureCACertFile` -> `EnsureCACertInstalled` |
| 系统信任 | macOS：`internal/cursor/darwin_cert.go:93-130` 安装到 `login.keychain-db` |
| Node CA | `internal/cursor/settings.go:72-97` `SetSystemNodeExtraCACerts`，darwin 执行 `launchctl setenv NODE_EXTRA_CA_CERTS` |
| Cursor 设置 | `internal/cursor/settings.go:23-29` 注入 `http.proxy`、`http.proxyKerberosServicePrincipal`、`http.proxySupport`、`cursor.general.disableHttp2`、`http.experimental.systemCertificatesV2`；期望值在 153-161 |
| 真实设置路径 | `internal/cursor/settings.go:565-589` -> `~/Library/Application Support/Cursor/User/settings.json` |
| 合成账号 | `internal/cursor/state_db.go:45-85` 写入 `cursorAuth/accessToken`、`refreshToken`、`cachedEmail`、`cachedSignUpType`、`stripeMembershipType`、`stripeSubscriptionStatus` |
| 真实状态库路径 | `internal/cursor/state_db.go:241-265` -> `~/Library/Application Support/Cursor/User/globalStorage/state.vscdb` |
| 启动 | `internal/client/cursor_start.go:90-100` 注入合成账号；267-297 启动 backend Host + MITM proxy；327-364 settings plan/apply、失败恢复、重启 Cursor |
| 代理服务 | `internal/client/service.go:146-185` 默认使用真实 settings store；`internal/cursor/settings.go:127` 可通过 `NewUserProxySettingsStore(settingsPath)` 指定隔离路径 |

### 3.2 MITM 的转发规则 `[静态]`

- `interceptRequest`（`internal/mitm/service.go:469-491`）：先删除入站 `X-Server-Upstream-URL`，再按 host/path 判断；
- `shouldForwardToLocalBackend`（`internal/mitm/traffic_class.go:29-34`）：
  - host 必须是 `api2.cursor.sh`、`api3.cursor.sh` 或 `*.cursor.sh`（含 `agentn.api5.cursor.sh`）；
  - path 分类不能是 `unknown`；
- 受管路径转发本地 backend；非受管路径透明回源；
- 受管路径包括 `agentservice/`、`bidiservice/`、`aiservice/`、`dashboardservice/`、`analyticsservice/` 等；
- `extensions-control` 不属于已知前缀 -> `unknown` -> 透明回源真实 `api2`；
- marketplace 不在 host 白名单 -> 透明回源真实 `marketplace.cursorapi.com`。

### 3.3 真实 GUI 为什么能工作 `[推断]`

BYOK 的实际工作方式不是“改写端点”，而是：

1. 用 settings 把 Cursor 的 HTTP 代理指向本地 MITM；
2. 把本地 CA 安装进登录钥匙串，让 Cursor/Electron 信任 MITM 的 TLS 证书；
3. `disableHttp2=true` 强制 HTTP/1.1 + SSE，使 MITM 能解析 `RunSSE`/`BidiAppend`；
4. MITM 按 host/path 把受管 Agent/控制面请求转发到本地 backend；
5. 本地 backend 用 `LocalRelayToken`/mock 账号响应；需要真实上游的路径原样回源；
6. 状态库里注入合成账号，让 UI 认为已登录。

因此真实 GUI 依赖 **系统级 CA 信任 + 真实 settings + 真实 state DB + 本地 MITM**；它不是“只改一个环境变量”。

### 3.4 能否用于隔离 GUI 而不接触真实账号/配置 `[推断]`

**可复用的部分：**

- `NewUserProxySettingsStore(settingsPath)` 可指向隔离 settings；
- `InjectCursorUserInfo` 的路径可由隔离 `HOME` 重定向（macOS `os.UserConfigDir` 走 `$HOME/Library/Application Support`）；
- Host/MITM 二进制本身可独立启动；
- `NODE_EXTRA_CA_CERTS` 可以只作为子进程环境变量传入，不必用 `launchctl`。

**不能直接复用的部分：**

- `EnsureCACertInstalled` 默认写 `login.keychain-db`，属于用户级系统信任库；本任务边界不允许；
- `SetSystemNodeExtraCACerts` 默认 `launchctl setenv`，是会话级系统环境；不允许；
- 默认 settings store 指向真实 `~/Library/Application Support/Cursor/User/settings.json`；
- 默认 state DB 指向真实 `state.vscdb`；
- `cursor_start.go` 的启动/重启逻辑面向真实 Cursor 进程。

**结论：** 现有 BYOK 的架构可借用，但生产实现不能直接用于隔离 GUI。若要隔离 MITM，需要额外解决“隔离 CA 信任”问题（例如一次性 VM 内使用 `--ignore-certificate-errors`，或独立 keychain），并确认 main 进程 Node 流量不会绕过代理。该路径比 `--test-backend-url` 复杂，且仍然需要外部网络隔离，因此不作为首选。

---

## 4. Q4：是否存在不改真实配置、不登录真实账号的安全路径

### 4.1 路径对比

| 路径 | 机制 | 真实账号/配置接触 | 网络隔离 | 评价 |
|---|---|---|---|---|
| **A. `--test-backend-url` + 本地 Host** | 隔离 GUI 传 `--test-backend-url http://localhost:PORT`；`disableHttp2=true`；state DB 注入 `InjectAuthToken`；独立 `--user-data-dir`/`HOME`/`TMPDIR` | 无真实账号；无真实 settings/state DB；无 CA/keychain | 仍需外部阻断硬编码 `api2/extensions-control` 与 marketplace | **首选**；需要 GUI 运行授权 + 网络隔离授权 |
| **B. 隔离 MITM + 隔离 CA** | 独立 settings 指向本地代理；独立 CA；`--ignore-certificate-errors` 或独立 keychain；`NODE_EXTRA_CA_CERTS` 子进程 env | 可做到无真实账号/配置；但 CA 信任是难点 | 代理可应答硬编码端点，但 main 进程 Node 可能绕过代理，不能单独作为证明 | 备选；复杂度和不确定性高 |
| **C. 独立用户/VM + host-only 网络** | 在 VM 内跑隔离 GUI + 本地 Host；host-only 网络，无 NAT/外网 | 无真实账号/配置 | 结构性隔离，最强 | **证明级首选**；需要 VM/用户环境授权 |
| **D. agent-host/daemon/CLI 本地协议** | CLI 已证明可读 `CURSOR_API_ENDPOINT` + 合成 token；daemon 也有 `resolveBackendUrl` | 无真实账号 | 可用 sandbox/本地 Host | 只能证明 CLI/agent-host 路径；不覆盖工作台 Composer；fork 语义未验证 |
| **E. 真实登录 + 隔离 user-data** | 用真实账号登录隔离实例 | **接触真实账号** | 取决于环境 | **不可接受**；除非用户单独明确授权 |
| **F. 复制真实 token/cookie/user-data** | 把真实认证材料复制到隔离实例 | **复制真实认证** | 不改变 | **不可接受**，违反本轮边界 |
| **G. 修改系统代理/安装 CA 到 login keychain** | 复用 BYOK 生产安装逻辑 | 修改系统级配置 | 有 | **需用户单独授权**，且不属于“不改真实配置” |
| **H. 仅 `sandbox-exec` 网络拒绝** | `deny network-outbound` | 无 | **已被证明无效**：Electron 仍访问真实 api2/marketplace | **拒绝**，不得作为隔离证明 |

### 4.2 路径 A 的静态可行性 `[静态]+[推断]`

补充：产品内还存在内建的 `switchToLocalExceptCppServer()`（“FullLocal”）模式，它把 `backendUrl` 设为 `https://localhost:8000`，并通过 `getAgentBackendUrls()` 得到本地 Agent URL `[静态]`（`VD="https://localhost:"`、`localBackendPort()=8000`）。该模式仍要求本地 HTTPS 证书，并会改写 `websiteUrl`/`authDomain` 等字段；它不比 `--test-backend-url http://localhost:PORT` 更简单，且未做运行验证，因此不作为首选。

```text
Cursor GUI（隔离 user-data/HOME/TMPDIR）
  --test-backend-url http://localhost:PORT
  settings: cursor.general.disableHttp2=true
  state DB: cursorAuth/* = runtime.InjectAuthToken
        |
        v
renderer startup Connect transport
  - Unary / ServerStreaming -> resolveBaseUrl(AgentService) -> backendUrl = http://localhost:PORT
  - BiDi Run -> fallback extension host
        |
        v
extension host AiConnectTransportHandler
  - disableHttp2=true -> useHttp2=false, baseUrl=backendUrl(localhost)
  - Run -> RunSSE (Vur/Zor/Yor)
        |
        v
本地 Host（隔离端口）
  - /agent.v1.AgentService/RunSSE -> LocalRunSSE
  - /aiserver.v1.BidiService/BidiAppend -> LocalBidiHandler
  - Dashboard/GetCurrentPeriodUsage 等有本地 mock handler
  - token == LocalRelayToken -> hasOfficialIdentity=false -> local
```

前提条件：

1. `--test-backend-url` 确实进入 renderer 的 `environmentService.args`（静态构造函数存在，运行时未验证）`[未知]`；
2. `disableHttp2=true` 被 extension host 读取（隔离 settings 已设置，运行时未验证）`[未知]`；
3. Host 的 `RunSSE` handler 接受工作台请求形态（含 `transcriptParentConversationId` 等）`[未知]`；
4. 本地 Host 能响应/容忍 Composer 启动时的控制面请求（如 `GetCurrentPeriodUsage`）`[静态有 handler，运行未验证]`；
5. 外部网络隔离能阻断 `extensions-control` 与 marketplace 的真实外联 `[未知，取决于隔离方式]`。

### 4.3 路径 A 的最大缺点

- `--test-backend-url` 是开发/测试参数，不是产品正式配置；它只覆盖 `cursorCreds` 派生的 URL，不覆盖 `product.json` 的 gallery/control；
- 若 renderer args 传递失败，请求会静默回到真实 `api2`/`agentn`，因此必须有运行门禁；
- 本地 Host 的路由/请求形态可能与工作台不完全兼容（尤其 `RunSSE` 的 bidi 语义、fork 字段）；
- 仍然需要外部网络隔离；`sandbox-exec` 已被否决。

### 4.4 是否有“完全无系统改动”的路径

- 如果“无系统改动”指不装 CA、不改真实 settings、不登录真实账号：**路径 A 满足**，但仍需阻断硬编码域名的真实外联；这通常需要防火墙/VM/独立用户等系统级手段。
- 如果“无系统改动”同时禁止任何防火墙/VM/网络命名空间改动：**没有可接受的 GUI 运行路径**。此时只能做静态分析、CLI/agent-host 验证，或等用户单独授权隔离环境。
- 这一点必须在下次 GUI 尝试前由用户明确选择；不能默认使用真实账号或系统级 CA。

---

## 5. Q5：再次尝试 GUI 前的“认证/端点”门禁

以下门禁按顺序执行；任一门失败即停止，不得以“先跑起来看看”跳过。

### G0 预检（无 GUI）`[已在本轮完成]`

| 检查 | 通过标准 | 本轮结果 |
|---|---|---|
| 真实配置未变 | 4 个真实配置 SHA-256 与基线一致 | 通过 `[哈希]` |
| 现有进程未动 | PID 3597（Cursor）、PID 1365（BYOK）存活 | 通过 |
| 隔离目录 | 新 `--user-data-dir`、`--extensions-dir`、`HOME`、`TMPDIR`；无真实 user-data 软链 | 需下次执行 |
| 合成身份 | 隔离 state DB 的 access/refresh token 哈希 == `runtime.InjectAuthToken` | 上轮通过 `[哈希]` |
| CA/代理 | 路径 A 不需要 CA；若用 MITM，CA 不得写入 login keychain | 需下次执行 |

### G1 端点证明（GUI 已启动，但未发 Composer 消息）

通过标准：

1. 隔离 GUI 使用 `--test-backend-url http://localhost:PORT` 启动；
2. 打开 `Cursor Agents` 后，本地 Host 日志出现至少一条来自 GUI 的请求（例如 `DashboardService/GetCurrentPeriodUsage`、`ServerConfigService/*`、`HealthService/*`）；
3. 该请求的 Authorization 是合成 token，且 Host 识别为本地身份；
4. Host 日志中不存在指向非 loopback 的 `X-Server-Upstream-URL` 转发；
5. 本地 mock/Host 计数从 0 变为 >0。

失败处理：

- 若 Host 仍为 0：先检查 `--test-backend-url` 是否进入 renderer args（`environmentService.testBackendUrl`），再检查是否被单实例/启动器吞掉；**不得**改用真实登录或复制真实 user-data。
- 若 Host 收到请求但 Host 日志显示 `ForwardToUpstream` 到真实主机：立即停止，检查 token 是否等于 `LocalRelayToken`、路由是否命中本地 handler。

### G2 真实控制面 0 次证明

这是最难、也是最关键的门禁。优先级从强到弱：

1. **VM host-only（结构性证明）**：VM 无 NAT/外网，GUI + Host 都在 VM 内；任何真实 `api2`/marketplace 请求在结构上不可达。通过标准：在 VM 内对非本地地址发起 canary 请求，必须失败；GUI 运行期间 Host 之外无成功外联。
2. **防火墙/pf（需用户授权）**：对隔离进程/用户阻断非 loopback 出站；通过标准：canary 失败 + 运行期间无真实响应。注意 pf 是系统级改动，必须单独授权。
3. **进程级观测（只能作为辅助，不作为证明）**：`lsof -i -n -P -p <pid>` / `nettop` 采样；短连接可能漏采，不能单独证明 0 次。

无论采用哪种方式，都必须同时满足：

- 上一轮已证实的 `api2/extensions-control` 与 marketplace 请求不再成功（连接失败/被拒绝，而不是 200）；
- 真实配置哈希保持不变；
- 没有向真实 `api2`/`agentn` 发送任何 Bearer token（即使是合成 token，也不应到达真实主机）。

若无法建立 G2，**不得发送 Composer 消息**；只能停留在静态/CLI 验证。

### G3 认证语义门禁

通过标准：

1. 隔离 state DB 的 `cursorAuth/accessToken` 与 `refreshToken` 均等于 `runtime.InjectAuthToken`（哈希比对，不落盘原文）；可选用 `--override-cursor-auth-token` 注入 access token，但 refresh token 仍须在隔离 state DB 中；
2. 本地 Host 的 `hasOfficialIdentity()` 对该 token 返回 false（本地身份）；
3. `isAuthenticated()` 为 true（token 存在）；
4. 若 `GetCurrentPeriodUsage`/`GetMe`/`GetPlanInfo` 失败，错误必须来自本地 Host 的固定 mock/固定错误，而不是真实控制面；
5. 不得为了“让 UI 通过”而注入真实账号、真实 token、真实 cookie，或伪造可通过真实 `api2` 的 JWT。

失败处理：

- 本地 Host 返回 `ERROR_NOT_LOGGED_IN`：说明 token 不是 `LocalRelayToken` 或请求被转发到真实上游；停止，检查 token 哈希与路由。
- 真实 `api2` 返回 `ERROR_NOT_LOGGED_IN`：说明端点仍未改写；停止，回到 G1。
- UI 因 plan/usage 失败而阻塞：先检查本地 Dashboard handler 是否被调用；不得用真实账号“补登录”。

### G4 Composer 请求证明

通过标准：

1. 发送一条合成 prompt（无真实业务数据、无真实工具副作用）；
2. Host 日志出现 `/agent.v1.AgentService/RunSSE`（或 `/aiserver.v1.BidiService/BidiAppend`），并带本轮合成的 conversation/run 标识；
3. Host 日志不出现 `/agent.v1.AgentService/Run`（若出现，说明 `disableHttp2` 未生效或走了 bidi 路径）；
4. Host 未向非 loopback 转发；
5. UI 返回合成响应或固定错误类别；若仍出现 `ERROR_NOT_LOGGED_IN`，按 G3 处理，不得注入真实认证。

### G5 fork 证明（仅在 G4 通过后）

通过标准：

1. 从真实 UI 入口触发 fork；
2. Host 日志/本地数据结构出现 `transcriptParentConversationId`（或对应的 fork 字段）；
3. 子会话与父会话的关联可在本地 DB 核实；
4. 负对照：新建普通会话不得携带 parent/fork 字段；
5. 全程无真实模型调用、无真实控制面请求。

---

## 6. Q6：剩余未知与最小安全验证顺序

### 6.1 剩余未知（按承重程度排序）

| ID | 未知项 | 类型 | 为什么重要 |
|---|---|---|---|
| U1 | `--test-backend-url` 是否真的进入 renderer 的 `environmentService.args` | `[未知]` | 若没有，路径 A 整体失效 |
| U2 | `disableHttp2=true` 是否在 extension host 生效并触发 `Run` -> `RunSSE` | `[未知]` | 否则会走 bidi `Run`，Host 无处理器 |
| U3 | 本地 Host 的 `RunSSE` 是否接受工作台请求形态（含 `transcriptParentConversationId`） | `[未知]` | 决定 Composer 能否真正跑通 |
| U4 | Composer 在 plan/usage 本地 mock 下是否继续执行 | `[未知]` | 决定认证门禁是否足够 |
| U5 | 本地 Host 的 agent run/fork 是否需要真实会话/DB 状态 | `[未知]` | 决定 fork 能否在隔离环境完成 |
| U6 | 可接受的网络隔离方式（VM / pf / 独立用户） | `[未知]` | 没有它就不能证明真实控制面 0 次 |
| U7 | 除 `product.json` 外是否还有其他硬编码真实端点 | `[未知]` | 需要运行期抓包枚举，静态搜索不能穷尽 |
| U8 | agent-host/daemon/CLI 路径是否支持 fork 语义 | `[未知]` | 仅作为备选路径评估 |

### 6.2 最小安全验证顺序

**S0（本轮已完成）**：静态锚点 + 既有日志 + 真实配置/PID 哈希基线；不启动 GUI。

**S1（无 GUI）**：本地 Host + synthetic `RunSSE`/`BidiAppend` 请求（curl/本地脚本），token 用 `InjectAuthToken`；验证本地 handler、日志字段、`hasOfficialIdentity` 行为；不访问真实网络。

**S2（无 GUI）**：准备隔离启动配方（`--test-backend-url http://localhost:PORT`、`--user-data-dir`、`HOME`、`TMPDIR`、`disableHttp2`、合成 state DB）；核对不触碰真实配置/进程。

**S3（GUI，需用户授权）**：先建立 G2 网络隔离；启动隔离 GUI；执行 G1/G3；不发送 Composer 消息。

**S4（GUI，需用户授权）**：发送一条合成 Composer 消息；执行 G4；观察 Host `RunSSE` 日志与 UI 结果。

**S5（GUI，需用户授权）**：仅当 G4 通过后触发 fork；执行 G5 正反对照。

### 6.3 停止规则

- 任何真实 `api2`/`agentn`/marketplace 请求成功（非连接失败）-> 立即停止；
- 真实配置哈希变化 -> 立即停止；
- 需要真实登录、复制真实 token/cookie/user-data、安装 CA 到 login keychain、`launchctl` 系统环境 -> 停止并请求用户单独授权；
- `sandbox-exec` 不能作为隔离证明；上一轮已证伪；
- 静态字符串搜索只能证明代码路径存在，不能证明运行路径；不得用 bundle offset 替代 Host 日志/UI 证据。

---

## 7. 证据与命令附录

### 7.1 本轮只读命令（摘要）

- 对 `out/main.js`、`workbench.desktop.main.js`、`cursor-always-local/dist/main.js`、`cursor-agent-host/*`、`daemon.cjs`、`engine.cjs` 做字面量搜索与 offset 上下文提取（Node `fs.readFileSync` + `indexOf`，只读）；
- 读取 `product.json` 的 `version`/`commit`/`extensionsGallery`；
- 对隔离 state DB（`/tmp/wsb-gui-fork-20261210/user-data2/User/globalStorage/state.vscdb`）做 token 哈希比对（仅输出 SHA-256 前缀与长度，不输出 token）；
- 对 4 个真实配置做 SHA-256（仅输出哈希前缀/后缀与字节数）；
- `ps -p 3597/1365` 核实现有进程存活；
- 读取既有 `composer.log`、`network-summary.log`、`cp-mock.log` 的字段/计数，不输出提示词、正文、Blob、cookie、真实账号信息。

### 7.2 真实配置基线 `[哈希]`

| 文件 | SHA-256（截断） | 字节数 |
|---|---|---:|
| `~/.cursor/cli-config.json` | `d03791daa6c5…d0630c` | 3574 |
| `~/.cursor-local-assistant-v2/config.yaml` | `b11f8d84479e…cfd6f2` | 36306 |
| `~/Library/Application Support/Cursor/User/settings.json` | `cd3aefca7144…4ea29a` | 734 |
| `~/.cursor/agent-cli-state.json` | `e6f84a13f992…d6f6d5` | 94 |

本轮分析前后未修改这些文件；PID 3597/1365 存活。

### 7.3 上轮隔离日志计数 `[日志]`

- `composer.log`：按行计数 `ERROR_NOT_LOGGED_IN` 5、`Authentication error` 5、`ConnectError` 5、`action":"login` 1、`isRetryable":false` 5；`RunSSE`/`BidiAppend`/`AgentService`/`api2.cursor.sh`/`transport` 均为 0；
- `network-summary.log`：`api2.cursor.sh/extensions-control` 1 次 GET 200；`marketplace.cursorapi.com` 4 次 GET 200；
- `cp-mock.log`：仅 1 条 `/healthz`，GUI 来源 0；
- 原始 `network-shared.log` 含响应头/cookie，已删除；仅保留 URL/method/status 摘要。

### 7.4 版本与边界

- Cursor：`3.29.15`，commit `86776fcb`；
- BYOK：`2.1.0`；
- 本轮未启动 GUI、未发起网络请求、未读取真实 token/cookie、未修改配置、未 commit/push；
- 本文不含提示词、正文、Blob、cookie、真实账号信息；token 仅以哈希/长度出现。

---

## 8. 当前状态

- 分析状态：**完成（静态 + 既有日志 + 只读哈希）**；
- 运行状态：**未进入运行验证**；上一轮 GUI Phase 0 仍为 BLOCKED；
- 结论强度：端点根因与 token 身份为 `[静态]+[哈希]+[日志]` 交叉支持；`--test-backend-url` 的运行时传播、Host 的 `RunSSE` 兼容性、fork 语义仍为 `[未知]`；
- 下一步不是直接重跑 GUI，而是先由用户选择网络隔离方式并授权 S3；未获得授权前，不启动 GUI、不发送 Composer 消息、不接触真实账号。
