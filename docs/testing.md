# 这次改动，该跑哪些测试？

先问一句：**这次改动后，什么表现应该变好，什么表现不能被顺带改坏？** 从这两件事选测试，不必每次都跑全仓库。

## 先决定跑多少

```text
[说清这次改了什么]
  |
  +-- 只改 README 等说明文字？
  |     `-- 检查文字和链接，不用跑程序测试。
  |
  +-- 只改一个地方的表现，例如翻译？
  |     `-- 只跑对应测试；不相关的后端不用跑。
  |
  +-- 还有别处在用你改的接口、数据或配置？
  |     `-- 两边都测：既测改动的一边，也测使用它的一边。
  |
  +-- 改到保存失败、重试、取消或同时读写？
  |     `-- 加测相应异常；只测正常流程发现不了这类问题。
  |
  `-- 还是说不清会影响哪里？
        `-- 先扩大到受影响的模块，必要时再跑更广的测试。
```

上面几条可以同时成立。比如修复“跨午夜后首页少算请求”，不仅要测后端查出的数据，还要测前端显示；如果同时改了日志读写方式，再加并发读写测试。

| 你改了什么 | 先选哪个场景 |
| --- | --- |
| 界面翻译文字 | `frontend-i18n`，不用顺手跑 Go |
| 首页统计或日志跨日查询 | `reports-cross-day`，已经包含后端、前端及两者之间的数据传递；改了同时读写，再加 `reports-race` |
| 保存设置 | 界面里的保存行为选 `frontend-settings`；后端写失败后要保留旧数据、还能重试，选 `persistence-failure` |
| 会话取消、迟到的工具结果 | `stream-isolation`；改了多条请求同时处理的逻辑，再加 `stream-isolation-race` |
| 多个 Go 模块共用的接口或数据格式 | 看 `cross-module-contract`，再确认预览里有这次受影响的模块 |

只动一个独立 Go 模块，就选它自己的场景。`frontend-full` 跑前端全套测试，`go-wide` 只跑根 Go 模块；根目录的 `go test ./...` 不会进入 `cursor-tab-server`、`tools/cursor-cli-model-pool` 和 `tools/log-analyzer`。

## 复制命令：找场景、看计划、实际运行

从仓库根目录运行。前端依赖等按[贡献指南](../CONTRIBUTING.md)准备；运行 Go 测试前请备好依赖缓存，因为选测工具不会下载 Go 依赖。

```sh
# 不知道场景名称？先看列表。
task test:select -- --list

# 以改翻译为例：先看会执行哪些命令、在哪个目录执行。
task test:select -- --scenario frontend-i18n --preview

# 确认选对了，再去掉 --preview，实际运行。
task test:select -- --scenario frontend-i18n
```

- 没装 Task？把命令开头的 `task test:select --` 换成 `node scripts/test-scenarios.mjs`，后面的选项不变。
- 不知道某个文件可能影响什么？用 `task test:select -- --changed-path frontend/src/i18n/locales/zh-CN.json` 查候选。单独使用时，工具给出提示后会提醒“未选择任何场景”，不会运行测试。没给候选也不代表没影响，回到上面的图按行为判断。
- 一次要测两件事？把 `--scenario` 写两次，例如 `task test:select -- --scenario reports-cross-day --scenario reports-race`。相同命令会合并，不重复跑。

## 怎么知道这次测好了？

```text
[做了哪一步？]
  |
  +-- 只看列表、路径提示或预览 --> 尚未运行，不算通过。
  |
  `-- 实际运行了 --> 看报告：
        +-- 必要项目都跑到且通过 --> 所选范围通过。
        +-- 有测试失败           --> 查明原因，修复后复跑。
        `-- 没匹配到、跳过、跑不了 --> 还没验证，说明缺什么。
```

报告里的“无用例匹配”通常说明筛选没选到测试；“环境受阻”可能是缺工具或依赖。两者都不能因为没有报出断言失败，就当成通过。也别把“所选范围通过”说成整个项目都通过了。

提交合并请求时，写清一两句话：**改了什么、为什么跑这些、结果和耗时、还有哪些没验证。** 例如：“只改界面翻译，跑 `frontend-i18n`，两条命令通过，耗时约 0.7 秒；未跑后端，也未在真实桌面界面验收。”

这些测试使用本地模拟和隔离的测试数据，不代替真机、已安装的 Cursor 客户端、真实账号或服务商的验收。

## 通道切换改动的合并前检查

从仓库根目录运行：

```sh
go test ./internal/backend/... -count=1 -timeout=8m
go test -race ./internal/backend/forwarder -count=1 -timeout=5m \
  -run 'Test.*(Cancel|ChannelSwitch|Generation|ImportBlobResolvedEventsAreNotCapped|Terminal|BackgroundWorker)'
```

完整后端套件包含转发器和模型路由。检查导入中取消、导入失败后迟到取消、取消后上游完成、快速切换和旧代次隔离；确认实际发出的模型请求与运行时、终态的渠道 ID/名称一致。导入未请求上游时没有实际渠道。取消来源无法由协议确认时保留 `unknown_cancel`。如果涉及 Host 或转发器关停，再用 `GOMAXPROCS=1 go test ./internal/backend -run '^TestHostGetManagedSkillsUnsignedFallbackEmptySkills$' -count=1000 -timeout=3m` 复检临时目录清理。

<details>
<summary>按需查看：实跑耗时和覆盖清单</summary>

以下是过往 macOS arm64 环境在依赖和缓存准备好后记录的耗时，不是本次运行结果，也不是耗时承诺。

| 场景 | 当时实跑结果 |
| --- | --- |
| `frontend-i18n` | 2 条命令通过，约 0.7 秒 |
| `reports-cross-day` | 4 条命令通过，约 8.7 秒 |
| `imported-history` + `persistence-failure` + `request-prefix` | 3 条命令通过，约 9.6 秒 |
| `cross-module-contract` | 根模块及三个独立模块的 4 条命令通过，约 16.5 秒 |
| `stream-isolation` | 1 条定向命令通过，约 33 秒；未同时运行竞态检测 |

想查某个历史故障已经测到了哪里、还缺什么，见[覆盖清单](testing-coverage-ledger.md)。修改选测工具本身时，用 `node --test scripts/test-scenarios.test.mjs` 验证它是否正确选中、去重及报告结果。其他选项可用 `task test:select -- --help` 查询。

</details>