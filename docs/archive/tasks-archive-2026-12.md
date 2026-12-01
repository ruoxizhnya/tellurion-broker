# tasks archive — 2026-12

> 规则见 [`README.md`](README.md)：任务在 `docs/TASKS.md` 标 ✅（附日期）后整条移入本文，`TASKS.md` 只留未完成项。
> 本文**不参与**任何 CI 校验，也不作为当前依据引用——它记录的是「当时怎么做的、证据在哪」。

## 检索索引

| ID | 标题 | 收口日期 | commit | 证据 |
|---|---|---|---|---|
| `BROKER-V17-ARRIVAL-PRICE-PASSTHROUGH` | 执行账本 `arrival_price` 回传（原 ⛔ 跨仓阻塞） | 2026-12-01 | 见 `git log --grep BROKER-V17-ARRIVAL-PRICE-PASSTHROUGH` | 本文 §1.3；`internal/gateway/arrival_price_test.go`、`internal/httpapi/arrival_price_test.go` |
| `I-V36.P5`（broker 腿） | 无 ACK 不得视为成交 —— 通道边界门禁（`E-V36-2`） | 2026-12-01 | 见 `git log --grep I-V36-P5` | 本文 §2.3；`internal/gateway/ack_gate_test.go`、`reports/v2/COVERAGE.d/E-V36-2-broker-ack.md` |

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

---

## I-V36.P5（broker 腿）· 无 ACK 不得视为成交 —— 通道边界门禁（`E-V36-2`）[P1] ✅ 2026-12-01

### 2.1 原文（立单时）

- **① 目标**：在通道边界钉住「柜台没回 ACK 时不得把订单当成交」：超时 / 丢包 / 重连后查单不确定一律按**未确认**处理，不拿本地状态冒充成交、也不当成「已受理」往上抛；未确认要能与已知失败区分；重放与重复查询不得把未确认推进成已成交。
- **② 上下文**：`tellurion-docs:docs/design/v2-0-implementation-design.md` §2.2 V-36 的 `I-V36.P5`（现状实测：「无 ACK；`broker.order_acks` 不可复用」）与 §3 矩阵 `E-V36-2`（原文：「broker `ackstore` 的 `TestMemoryAckStore*` 只测存储原子性；缺『无 ACK 不得视为成交』断言，由 `I-V36.P5` 补：**门禁未建**」）。仓内实测：`internal/ackstore` 的 `TestPgStore_ReservationWithoutAckStaysUnknown` 只钉住「占位无 ack」这一**存储事实**；`Mock` 只有 `Reject`（明确拒单）注入，**没有回执丢失注入**，因此「柜台不回 ACK」这条路径在测试里根本命中不了。
- **③ 要求**：① 回执缺失 → `unknown_state`，`ack` 必须为 `nil`（不得回 `accepted` / `filled`）；② 幂等映射只留占位，重放与重复查单都不得写出 ack；③ 未确认（`unknown_state`）与已知失败（`order_rejected` / `insufficient_buying_power`，带回执）必须是两个可机械区分的 code；④ 紧急清仓不得把未确认的卖出报成 `Sold`。
- **④ 约束与非目标**：**不做** ACK 落账（订单/持仓落账确认的唯一权威 = core `pkg/ledger`，ADR-048 D4/D5；设计明写**不复用** `broker.order_acks`）；不改 wire 形状、不新增表、不改契约 pin；不接真钱通道（ADR-0003 / 0005 冻结）。
- **⑤ 验收**：判据用例真跑命中（`go test ./internal/gateway -run '^TestAckGate' -v`，5 条）；破坏验证 = 去掉回执丢失判定 ⇒ 5 条全红，逐字节还原后复绿；收口前跑本仓全量。
- **⑥ 边界**：本仓只钉**通道边界**这一段；ACK 语义主体（落账确认）归 core `pkg/ledger/ack.go`（`I-V36.P5`），本仓不越界。
- **挂起腿（不在本仓，重开条件写死）**：`I-V36.P5` 主体 = `tellurion:pkg/ledger/ack.go` + 验收 `go test ./pkg/ledger -run TestAckChain -v`。**归属** = core 台账（`tellurion:docs/TASKS.md`）。**重开条件** = core 立 `I-V36.P5` 施工单并落 `pkg/ledger/ack.go`；若 ACK 形状需跨仓共享，先由 `tellurion-contracts` 发版、本仓再升 pin **消费**（本仓不做 ACK 落账、不建表）。在此之前 **`E-V36-2` 整体不得声称通过**。

### 2.2 施工记录（2026-12-01）

| 改动 | 落点 |
|---|---|
| 回执丢失注入 | `internal/gateway/mock.go` 的 `MockOptions.NoAck`（超时 / 丢包 / 发送后断连）；`Mock.PlaceOrder` 在 `Reserve` **之后**、`execute` **之前**判定 |
| 结论形状 | 命中时 `return nil, ErrUnknownState`（带「不得重发 / 先查单」提示）——**不**回 `accepted`，更不执行 `execute`（不撮合、不写本地订单状态、不动现金持仓） |
| 占位不被洗白 | `Reserve` 落下的占位不再改写；`Load` 到空 `Ack.Status` 的重放 / 查单路径维持既有 `unknown_state` / `OrderUnknown` 口径 |
| 门禁用例 | 新增 `internal/gateway/ack_gate_test.go`（5 条，见 §2.3） |
| 文档 | `docs/api-schema.md` §2.1 增「无 ACK 不得视为成交」不变量；`docs/ARCHITECTURE.md` §9.8 能力表 + §10 增量；`docs/TASKS.md` frontmatter + §二 跨仓指针 |

**没做的事（防误读）**：没有改 12 个 wire code、没有改 `broker.order_acks` 表结构、没有把 `order_acks` 当 ACK 用、没有新增契约字段。

### 2.3 验收与破坏验证

`-run` 真匹配证明（防「零匹配也 exit 0」）：

```
$ go test ./internal/gateway -list '^TestAckGate' -count=1
TestAckGate_NoAckIsNotAFill
TestAckGate_ReplayDoesNotPromoteUnackedOrder
TestAckGate_RepeatedQueryAfterReconnectStaysUnknown
TestAckGate_KnownFailureIsNotUnknown
TestAckGate_UnackedFlattenIsNotSold
ok  	tellurion-broker/internal/gateway	0.057s
```

| 用例 | 钉住的判据 |
|---|---|
| `TestAckGate_NoAckIsNotAFill` | 无回执 ⇒ `unknown_state` 且 `ack == nil`；映射留占位（`Ack.Status == ""`）；零成交、零持仓、现金不动 |
| `TestAckGate_ReplayDoesNotPromoteUnackedOrder` | 同 ID 同载荷重放 3 次仍是 `unknown_state` + `nil` ack，占位不被补写、不产生成交/持仓 |
| `TestAckGate_RepeatedQueryAfterReconnectStaysUnknown` | 断连 → 重连后连续查单仍是 `OrderUnknown` + 无成交事实；查单只读，不改写占位 |
| `TestAckGate_KnownFailureIsNotUnknown` | 明确拒单 ⇒ `ErrOrderRejected` + 非 nil 回执；无回执单 ⇒ `ErrUnknownState` + `nil` ack，且**不**匹配 `ErrOrderRejected` / `ErrOrderNotFound` / `ErrInsufficientBuyingPower` |
| `TestAckGate_UnackedFlattenIsNotSold` | `EmergencyFlatten` 对未确认卖出：`Sold` 空、`SoldTotal=0`、进 `Skipped`，持仓原样 |

全量（仓根，2026-12-01，无 `BROKER_TEST_DSN` ⇒ `ackstore` 的 DB 腿按设计 SKIP）：

```
gofmt -l .           空输出
go build ./...       EXIT=0
go vet ./...         EXIT=0
go test ./... -count=1 -coverprofile=<tmp>/broker-cover-v36.out
  cmd/brokergateway        ok  18.9%
  internal/ackstore        ok   4.8%（无 DSN）
  internal/gateway         ok  91.5%（改前 90.2%）
  internal/gateway/lot     ok 100.0%
  internal/httpapi         ok  76.7%
  internal/reconcile       ok  92.7%
go tool cover -func=<tmp>/broker-cover-v36.out | tail -1
  total: (statements) 75.1%    ← 门阈值 73%（AGENTS.md §2），通过
```

破坏验证（**`%TEMP%/broker-bv-v36` 目录副本**，共享工作树未执行任何变异）：

| 变异 | 结果 |
|---|---|
| M1 回执丢失判定失效（`if m.noAck != nil && m.noAck(req) {` → `if false && ...`，等于「没 ACK 也照常回成交」） | **红 5/5**：五条门禁用例全 FAIL（含 `TestAckGate_UnackedFlattenIsNotSold` 把未确认卖出报成 `Sold`） |
| 逐字节还原（用工作树原文件覆盖副本，SHA256 一致） | **绿 5/5**，`ok tellurion-broker/internal/gateway` |

### 2.4 未覆盖 / 边界（不冒充通过）

1. **`E-V36-2` 整体仍未通过**：账本侧判据 `TestAckChain`（core `pkg/ledger`）未建，属 `I-V36.P5` 主体，按设计挂起（归属与重开条件见 §2.1 末条）。本仓只提供**通道边界**这一段，不足以给 `E-V36-2` 发牌。
2. **真实柜台未验证**：`XTPTrader` 仍是 fail-closed 骨架（X6c 挂起），超时 / 丢包的**真实**表现、柜台可查窗口对「未确认」的收敛随 X6c。
3. **Mock 不臆造柜台事实**：注入命中时不写本地订单状态、不撮合——语义是「网关没有拿到结论」，**不是**「柜台一定没执行」。真实世界里这一单可能已在柜台上，出口是查单 / 对账 / 人工介入（真钱不做自动补偿，`api-schema.md` §2）。
4. **ACK 落账不做**：ADR-048 D4/D5 已裁唯一权威 = core `pkg/ledger`；本仓建 ACK 表即双主，`db-schema.md` §1/§4/§5 的口径不变。
