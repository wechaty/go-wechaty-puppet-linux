# go-wechaty-puppet-linux

[![Go Reference](https://pkg.go.dev/badge/github.com/wechaty/go-wechaty-puppet-linux.svg)](https://pkg.go.dev/github.com/wechaty/go-wechaty-puppet-linux)
[![CI](https://github.com/wechaty/go-wechaty-puppet-linux/actions/workflows/ci.yml/badge.svg)](https://github.com/wechaty/go-wechaty-puppet-linux/actions/workflows/ci.yml)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![Powered by Wechaty](https://img.shields.io/badge/Powered%20By-Wechaty-brightgreen.svg)](https://github.com/wechaty)

[English](README.md) | 简体中文

跨平台纯 Go（`CGO_ENABLED=0`，支持 Linux、macOS、Windows 等操作系统）的 Wechaty Puppet，基于 **Linux 版微信 PC 协议** 实现（项目名中的 `linux` 指协议版本，而非限制只能在 Linux 上运行）。支持在 [go-wechaty](https://github.com/wechaty/go-wechaty) 中**作为内置 Puppet 进程内直接嵌入**，也支持通过 `service/` 包作为**远端 Wechaty Puppet Service（gRPC 服务）**运行，并提供 Chatie / 自定义 HTTP 服务发现上报能力。

## 架构概览

```mermaid
flowchart LR
  subgraph Builtin["内置 Puppet 模式 (examples/builtin-bot)"]
    Bot["go-wechaty 机器人"] --> Puppet["PuppetLinux"]
  end

  subgraph Remote["远端 Puppet Service 模式 (examples/service-server)"]
    Client["go-wechaty / 多语言 Wechaty 客户端"] -->|gRPC + Health + FileBox| Srv["service.Server"]
    Srv --> RPuppet["PuppetLinux"]
    Srv -->|WebSocket or HTTP| Disc["DiscoveryReporter (api.chatie.io / HTTP)"]
  end

  Puppet --> ClientCore["internal/client + MMTLS + CDN"]
  RPuppet --> ClientCore
  ClientCore --> Wire["internal/protocol/wire + pbwire + pb (proto2)"]
```

## 核心特性

- **跨平台纯 Go 无 CGO**：全包及示例均支持在 Linux、macOS、Windows 等平台上使用 `CGO_ENABLED=0` 编译与运行。
- **基于 Proto2 维护的线协议**：协议定义集中于 `proto/mm/*.proto`，生成 `internal/protocol/pb`，并通过 `internal/protocol/pbwire` 执行严格的有界校验。
- **登录二维码自动解码与过期自动刷新**：默认 `QRCodeFormatAuto` 会自动解码二维码图片并在 `OnScan` 中输出登录链接（解码失败时自动回退为 PNG Data URI），`Options.OnQRCode` 始终保留原始 PNG 字节回调；当二维码过期、被取消或被拒绝时默认按 `QRRefreshInterval`（默认 `2s`）自动重新拉取新二维码（支持通过 `DisableQRAutoRefresh`、`MaxQRRefreshes` 与 `DisableLoginTimeout` 精细控制）。
- **本地加密状态持久化与自动恢复**：配置 `StateDir` 后使用 `0700`/`0600` 权限与 AES-256-GCM 加密保存登录凭据、`NewSync` 游标与联系人/群缓存。
- **远端 Wechaty Puppet Service（`service/`）**：
  - 同时兼容 `github.com/wechaty/go-wechaty v0.4.15`（`insecure_<token>`、`:authority`、`MessageFileStream`/`MessageSendFileStream`）以及多语言 Wechaty 客户端（`Wechaty <token>`、TLS、`Upload`/`Download`、`grpc.health.v1.Health`）。
  - 内置 `ChatieDiscoveryReporter`（连接 `wss://api.chatie.io/v0/websocket`，子协议 `io|0.0.1`，响应 `hostieGrpcPort` 等 JSON-RPC 查询）与 `HTTPDiscoveryReporter`。

## 运行与升级注意事项

- 启用同步时，登录事件表示认证完成，Ready 表示首轮有界同步完成（不保证所有历史分页已拉完）。可用带超时的 `WaitInitialSync(ctx)` 等待；终止性同步错误会通过错误事件报告。Stop 后可再次 Start，Close 后不可重启。
- 同步游标在本地消息回调返回后提交。异常中断可能重放消息；带去重键的同步消息使用稳定 ID。业务方应按 ID 幂等处理。远端事件流没有逐条确认；无人订阅时只保留最近 `EventQueueSize` 条消息供下一位订阅者读取，进程重启不保留。重要事件排队失败时断开慢订阅者并返回 `ResourceExhausted`，请重连并核对业务状态。可通过 `Server.EventOverflows()` 监控溢出。
- `StateDir` 或自定义 `Store + KeyProvider` 会加密保存凭据、游标和快照。首次读取旧版明文快照时，会先写入加密副本再删除明文。升级前请备份状态目录和密钥，降级需一并恢复。仅提供自定义 Store 而不提供密钥时，只保存未加密的业务快照。
- 媒体消息不再通过 Text 暴露原始描述 XML。使用 FileName、MessageFile 或 MessageImage；大文件可能为一次性流。远端发送流超过 1 MiB 后使用私有临时文件，RPC 结束时清理。原生媒体编解码仍需要完整文件内存。

## 安装

```bash
go get github.com/wechaty/go-wechaty-puppet-linux
```

## 快速开始

### 1. 作为内置 Puppet 使用

直接通过 [`puppetlinux.NewPuppetLinux`](puppet.go) 构造并接入 `wechaty.NewWechaty`：

```go
puppet, err := puppetlinux.NewPuppetLinux(puppetlinux.Options{
	StateDir: ".wechaty-linux-state",
})
if err != nil {
	log.Fatal(err)
}
defer func() { _ = puppet.Close() }()

bot := wechaty.NewWechaty(wechaty.WithPuppet(puppet))
bot.OnScan(func(_ *wechaty.Context, qr string, status schemas.ScanStatus, data string) {
	if status == schemas.ScanStatusWaiting {
		qrterminal.Generate(qr, qrterminal.L, os.Stdout)
	}
	log.Printf("请扫码 [%s]: https://wechaty.js.org/qrcode/%s", status, url.QueryEscape(qr))
})
```

运行内置示例：

```bash
go run ./examples/builtin-bot
```

完整代码见 [examples/builtin-bot/main.go](examples/builtin-bot/main.go)。

### 2. 作为远端 Puppet Service 运行（`service/`）

#### 启动服务端宿主

```go
srv, err := service.NewServer(service.Options{
	Puppet:    puppet,
	Token:     "insecure_my-secret-token",
	Address:   ":8788",
	Discovery: service.NewChatieDiscoveryReporter(service.ChatieDiscoveryOptions{}), // 可选
})
```

使用环境变量启动 [`examples/service-server/main.go`](examples/service-server/main.go)：

```bash
WECHATY_PUPPET_SERVICE_TOKEN=insecure_my-secret-token \
WECHATY_PUPPET_SERVER_PORT=8788 \
WECHATY_DISCOVERY_MODE=chatie \
go run ./examples/service-server
```

常用环境变量说明：

- `WECHATY_PUPPET_SERVICE_TOKEN`：必填鉴权 Token（配合 `go-wechaty` 非 TLS 模式时请使用 `insecure_` 前缀）。
- `WECHATY_PUPPET_SERVER_PORT`：gRPC 监听端口（默认 `8788`）。
- `WECHATY_LINUX_STATE_DIR`：本地加密状态目录（默认 `.wechaty-linux-service-state`）。
- `WECHATY_LINUX_COMPUTER_NAME`：可选登录设备名称（默认通过 `os.Hostname()` 读取系统主机名，不可用或为 `localhost` 时回退 `"Linux"`，与标准 Linux PC 微信一致；在容器或每次重建主机名都会变化的环境中建议设为固定常规电脑名，以降低风控风险）。
- `WECHATY_LINUX_DEVICE_TYPE`：可选原生设备类型字符串（默认根据当前运行架构 `runtime.GOARCH` 自动映射为 `UnifiedPCLinux x86_64`、`UnifiedPCLinux aarch64` 或 `UnifiedPCLinux loongarch64`，其他架构回退 `UnifiedPCLinux x86_64`）。
- `WECHATY_QR_FILE`：可选原始登录二维码 PNG 保存路径（默认不写入文件，仅在设置时落盘）。
- `WECHATY_TLS_CERT_FILE`、`WECHATY_TLS_KEY_FILE`：可选 TLS 服务端证书与私钥路径。
- `WECHATY_DISCOVERY_MODE`：服务发现模式，支持 `none`（默认）、`chatie` 或 `http`。
- `WECHATY_DISCOVERY_URL`、`WECHATY_DISCOVERY_DEREGISTER_URL`：自定义 Chatie WebSocket 或 HTTP 注册/心跳/注销地址。
- `WECHATY_ADVERTISE_HOST`、`WECHATY_ADVERTISE_PORT`：可选对外上报的地址和端口覆盖值。

#### 连接 Go 或多语言 Wechaty 客户端

Go 客户端（[examples/service-client/main.go](examples/service-client/main.go)）：

```bash
WECHATY_PUPPET_SERVICE_TOKEN=insecure_my-secret-token \
WECHATY_PUPPET_SERVICE_ENDPOINT=127.0.0.1:8788 \
go run ./examples/service-client
```

Polyglot Wechaty（TypeScript / Python / Java）也可通过设置对应 `WECHATY_PUPPET=wechaty-puppet-service`、`WECHATY_PUPPET_SERVICE_TOKEN` 与 `WECHATY_PUPPET_SERVICE_ENDPOINT` 连接。

## 能力支持矩阵

| 能力 | 内置 Puppet | 远端 Service | 说明 |
| --- | :---: | :---: | --- |
| 扫码登录与自动恢复 | 支持 | 支持 | 默认自动解码二维码文本，失败回退 Data URI |
| 文本 / 图片 / 文件 / 链接 / 名片 / 位置收发 | 支持 | 支持 | 支持 FileBox 内联 Base64、UUID `Upload`/`Download` 及流式传输 |
| 消息撤回与转发 | 支持 | 支持 | 支持本人近期消息精确撤回及分类型转发 |
| 联系人查询、备注与标签管理 | 支持 | 支持 | 支持列表、详情、备注修改及联系人标签增删改查 |
| 群信息、群名、群公告及成员管理 | 支持 | 支持 | 支持建群、加减人、改群名、退群、群二维码、群公告 |
| 好友搜索与验证通过 | 支持 | 支持 | 支持微信号搜索、发送/接受好友申请 |
| 修改自身资料 / 发送小程序 / 修改头像 | 不支持 (`ErrUnsupported`) | `Unimplemented` | 自动映射为 gRPC `codes.Unimplemented` |

## Protocol Buffers 维护工作流

协议描述文件位于 [proto/mm](proto/mm)，生成代码位于 [internal/protocol/pb](internal/protocol/pb)：

```bash
make proto       # 重新生成确定性的 *.pb.go 代码
make proto-check # 校验生成文件与 proto/mm/*.proto 完全一致
```

> 说明：为兼容 `github.com/wechaty/go-wechaty v0.4.15`，`go.mod` 中的 `google.golang.org/grpc` 需固定保持在 `v1.45.0`。

## 安全与隐私设计

- 本地状态目录及加密密钥文件采用 `0700` / `0600` 权限，并通过 AES-256-GCM 加密存储敏感凭据。
- `internal/protocol/pbwire` 对所有协议编解码实施大小上限、字段计数、嵌套深度、线类型、32 位整数范围与防重复字段校验。
- `service.Server` 使用常量时间比对校验 `Wechaty <token>` 与 `:authority`，仅对 gRPC Health 检查免鉴权，并对内存 Blob 存储强制执行单文件/总容量/TTL 上限淘汰。

## 开源协议

本项目基于 Apache License 2.0 协议开源，详见 [LICENSE](LICENSE)、[NOTICE](NOTICE) 与 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。
