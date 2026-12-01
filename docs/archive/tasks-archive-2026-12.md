# tasks archive — 2026-12

> 规则见 [`README.md`](README.md)：任务在 `docs/TASKS.md` 标 ✅（附日期）后整条移入本文，`TASKS.md` 只留未完成项。
> 本文**不参与**任何 CI 校验，也不作为当前依据引用——它记录的是「当时怎么做的、证据在哪」。

## 检索索引

| ID | 标题 | 收口日期 | commit | 证据 |
|---|---|---|---|---|
| `BROKER-V17-ARRIVAL-PRICE-PASSTHROUGH` | 执行账本 `arrival_price` 回传（原 ⛔ 跨仓阻塞） | 2026-12-01 | 见 `git log --grep BROKER-V17-ARRIVAL-PRICE-PASSTHROUGH` | 本文 §1.3；`internal/gateway/arrival_price_test.go`、`internal/httpapi/arrival_price_test.go` |

---

## BROKER-V17-ARRIVAL-PRICE-PASSTHROUGH · 执行账本 `arrival_price` 回传 [P1] ✅ 2026-12-01

### 1.1 原文（立单时，⛔ 跨仓阻塞）

- **① 目标**：`/api/broker` 的下单/成交面回传 `arrival_price`（决策时点捕获价），供 core `pkg/ledger` 入账。
- **② 上下文**：`tellurion-docs:docs/adr/adr-048-metric-authority-and-tca-writeback-boundary.md` D5（Accepted，2026-12-01）——「形状由 core 账本定义，**broker 只回传**」；本仓 pin 的 `tellurion-contracts v0.11.0` 的 `broker/orders.go`（`OrderRequest` / `OrderAck` / `OrderState`）**无该字段**，本仓 grep `arrival` 0 命中；设计 `I-V17.P1` 同口径。
- **③ 要求**：contracts 增字段（在 `OrderRequest` 由调用方传入，或 `OrderAck`/`OrderState` 回带；形状由 core 账本定义），本仓升 pin 后在 `internal/gateway` 与 `internal/httpapi` 透传；缺值时按 D5 记「未覆盖」原因，**不得填 0**、不得用收盘价冒充。
- **④ 约束与非目标**：不改本仓契约形状（wire owner = contracts）；不接真钱通道（ADR-0003 + 0005 冻结）；不在本仓落执行账本（ADR-048 D4）。
- **⑤ 验收**：contracts 发版 + 本仓升 pin 后编译绿；新增用例证明「有值透传 / 缺值记未覆盖且不被填 0」；破坏验证 = 把缺值分支填 0 ⇒ 用例红。
- **⑥ 边界**：contracts 加字段 + 本仓透传；core 账本消费归 `tellurion`（`pkg/ledger`）。
- **重开条件**：contracts 出现 `arrival_price` 字段并发布（含兼容矩阵与 pin 链回写）；本仓升 pin 后另立施工单。

### 1.2 施工记录（2026-12-01）

前置核实：`tellurion-contracts` 已发 **`v0.12.0`**（annotated tag，commit `93a0567`），`broker/orders.go` 的 `OrderRequest` / `OrderState` 各带 `ArrivalPrice *float64`（`json:"arrival_price,omitempty"`）；`OrderAck` **刻意不加**（契约 CHANGELOG 已写明：到达价是订单级决策时点价格，回执面加会冻出没有消费方的承诺）。

| 改动 | 落点 |
|---|---|
| pin 升 `v0.11.0` → **`v0.12.0`** | `go.mod` / `go.sum`；登记面 `AGENTS.md` §4 表 + 注 |
| 回带：捕获才写键 | `internal/gateway/mock.go:236`（拒单状态）、`:258`（受理状态）——`capturedPrice(req.ArrivalPrice)`，复制值不共享指针 |
| 未捕获：不写键、不填 0 | `capturedPrice`（`mock.go:701`）nil 原样返回；`QueryOrder` 的 `unknown` 分支（本进程无捕获事实）同样不回带 |
| 显式 `0` / 负数 / `NaN` / `±Inf` | `Mock.validate` → `validArrivalPrice`（`mock.go:681`/`:690`）报 `ErrInvalidOrder`，校验在 `Reserve` **之前** ⇒ 未发送、未占幂等位 |
| 指纹**不含**该字段 | `internal/gateway/model.go:96` + 注释说明（指纹是 `broker.order_acks` 的持久化判据；算进去会把升级前占位的单判成 `duplicate_order`，把「必须查单」降级成「换 ID 重发」） |
| HTTP 面 | **无代码改动**（类型别名 + `omitempty` 天然透传）；新增用例钉住报文 |

设计取舍（两处，均写进 `docs/api-schema.md` §1.5.2/§1.5.3）：

1. **非法值报错，不静默当「未覆盖」**：显式 `0` 是调用方的脏数据，静默转 nil 会把「捕获到 0」洗白成「没捕获」，与 D5「缺失必须有显式状态」同样有害。故 400 `invalid_order`。
2. **指纹保持稳定**：`arrival_price` 不透传给柜台、不改变订单指令，且改指纹会破坏跨版本持久化记录的分诊（`unknown_state` 被误报为 `duplicate_order`）。代价是重放不重写第一次的捕获价——到达价是既成观测，重试本就不该回填。

### 1.3 验收与破坏验证

验收命令（仓根，2026-12-01）：

```
go build ./...   EXIT=0
go vet ./...     EXIT=0
go test ./...    cmd/brokergateway ok · internal/ackstore ok · internal/gateway ok ·
                 internal/gateway/lot ok · internal/httpapi ok · internal/reconcile ok
go test -cover ./internal/gateway/ ./internal/httpapi/
                 gateway 90.4% · httpapi 76.7%（新增 helper 行覆盖 validArrivalPrice 100% / capturedPrice 100%）
```

新增用例（`internal/gateway/arrival_price_test.go`、`internal/httpapi/arrival_price_test.go`）：

| 用例 | 钉住的判据 |
|---|---|
| `TestPlaceOrderEchoesCapturedArrivalPrice` | 捕获 10.25 而成交价 10 ⇒ 回带 10.25，wire 里 `arrival_price` 不得是成交价 |
| `TestRejectedOrderStillEchoesCapturedArrivalPrice` | 柜台拒单时捕获事实不变，同样回带 |
| `TestPlaceOrderKeepsArrivalPriceAbsentWhenNotCaptured` | 未捕获 ⇒ nil 且 wire 无该键（前置断言本单有成交价，防止拿成交价冒充） |
| `TestPlaceOrderRejectsIllegalArrivalPrice` | 0 / -0.01 / NaN / +Inf ⇒ `invalid_order`，且查单为 `order_not_found`、零成交（未发送未占位） |
| `TestArrivalPriceDoesNotChangeFingerprint` | 有无该字段指纹相同 |
| `TestArrivalPriceKeepsUnknownStateForOrdersReservedBeforeCapture` | 升级前占位 + 带到达价重试 ⇒ 仍是 `unknown_state`（不是 `duplicate_order`） |
| `TestReplayDoesNotOverwriteArrivalPrice` | 重放不改写第一次捕获价 |
| `TestEmergencyFlattenDoesNotInventArrivalPrice` | 清仓单无捕获 ⇒ 不回带，不编造 |
| `TestArrivalPriceRoundTripsOverHTTP` | POST 带 10.25 → GET 回 10.25，成交价仍是 10 |
| `TestAbsentArrivalPriceKeepsKeyOutOfWire` | 未捕获时 keyset 与 v0.11.0 报文一致（无该键） |
| `TestExplicitZeroArrivalPriceIsRejectedOverHTTP` | `arrival_price:0` ⇒ 400 `invalid_order` |

破坏验证（**在 `%TEMP%` 的目录副本里改坏、复跑、丢弃**，共享工作树未被执行过任一变异）：

| 变异 | 结果 |
|---|---|
| M1 删掉真实捕获（`capturedPrice(...)` → `nil`） | **红**：`TestPlaceOrderEchoesCapturedArrivalPrice`、`TestReplayDoesNotOverwriteArrivalPrice`、`TestArrivalPriceRoundTripsOverHTTP` |
| M2 未覆盖填 0（`nil` → `&0`） | **红**：`TestPlaceOrderKeepsArrivalPriceAbsentWhenNotCaptured`、`TestEmergencyFlattenDoesNotInventArrivalPrice`、`TestAbsentArrivalPriceKeepsKeyOutOfWire`、`TestOrderAndAccountPayloadShapes`、`TestLimitOrderCanBeCancelledOverHTTP` |
| M3 拿成交价冒充（`fillLocked` 写 `state.ArrivalPrice = &price`） | **红**：7 条（含两条报文 keyset 用例） |
| M4 指纹加入 `ArrivalPrice` | **红**：`TestArrivalPriceDoesNotChangeFingerprint`、`TestArrivalPriceKeepsUnknownStateForOrdersReservedBeforeCapture`、`TestReplayDoesNotOverwriteArrivalPrice` |
| M5 删掉合法性校验 | **红**：`TestPlaceOrderRejectsIllegalArrivalPrice`（四个子例）+ `TestExplicitZeroArrivalPriceIsRejectedOverHTTP` |

逐字节还原后复绿：`go test ./internal/gateway/ ./internal/httpapi/` 全 `ok`（还原即丢弃副本，本仓工作树自始至终只有终态改动）。

### 1.4 未覆盖 / 边界（不冒充通过）

1. **core 读侧不在本仓**：`tellurion:pkg/ledger` 消费 `arrival_price`、升 pin 与账本落库由另一路负责；本仓只保证「回带 / 不回带」两态在 wire 上可判。
2. **重放不携带捕获价**：`OrderAck` 无该字段（契约有意不加），同 ID 重放返回的是订单结论 + `idempotent_replay=true`，调用方据查单取 `OrderState.arrival_price`。
3. **重启后查单不带到达价**：本进程无捕获事实时不回带（`unknown` 状态）。要跨重启保留需把到达价写进 `broker.order_acks`（当前表只有指纹与回执），属新表结构变更，本单不做。
4. **XTP 通道未验证**：`XTPTrader` 仍是 fail-closed 骨架（所有路径 `channel_down`，X6c 挂起），「真钱通道回带」随 X6c 验收。
