# 可复用教训

## Electron 验收先证明网络隔离（2026-12-10）

- 运行反证：独立 HOME/user-data 和 sandbox-exec 下，Cursor GUI 仍发生真实控制面及扩展市场外联；同profile的curl拒绝外连不能证明Electron及其网络服务/XPC完整受限。
- 如何应用：要求零外部请求的GUI验收，先在实际完整进程树证明fail-closed外联阻断，再做交互；环境变量改端点不能代替网络限制。首次发现外联即停止交互，不继续发送探针；不通过真实登录或擅改系统级网络来绕过阻断。
- 本次证据：[同机GUI fork闸门](features/subagent-runtime-stability/evidence/same-host-gui-fork.md)。
