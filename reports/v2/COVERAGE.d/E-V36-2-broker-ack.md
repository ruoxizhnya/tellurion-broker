# E-V36-2 · 「无 ACK 不得视为成交」（broker 腿）

- **判据**：`tellurion-docs:docs/design/v2-0-implementation-design.md` §2.2 V-36 表 `I-V36.P5`、§3 矩阵 `E-V36-2`
  ——「ACK 缺失不视为成交」；原句点名 broker 侧缺口：「`ackstore` 的 `TestMemoryAckStore*` 只测存储原子性，缺『无 ACK 不得视为成交』断言」。
- **落点**：`tellurion-broker:internal/gateway/mock.go`（`MockOptions.NoAck` 回执丢失注入）+ `internal/gateway/ack_gate_test.go`（5 条门禁用例）。
- **范围裁决**：设计把 `I-V36.P5` 的**主体**落在 core `pkg/ledger/ack.go`（ACK = 订单/持仓落账确认，明写**不复用** `broker.order_acks`），验收为 `go test ./pkg/ledger -run TestAckChain -v`。本仓只做**通道边界**这一段，**不给 `E-V36-2` 整体发牌**。
- **日期 / 取证环境**：2026-12-01，Windows + Go 1.26.11，无 `BROKER_TEST_DSN`（`ackstore` 的 DB 腿按设计 SKIP）。
- **commit**：`git log --grep I-V36-P5`。

## 1. `-run` 真匹配证明（防「零匹配也 exit 0」）

```
$ go test ./internal/gateway -list '^TestAckGate' -count=1
TestAckGate_NoAckIsNotAFill
TestAckGate_ReplayDoesNotPromoteUnackedOrder
TestAckGate_RepeatedQueryAfterReconnectStaysUnknown
TestAckGate_KnownFailureIsNotUnknown
TestAckGate_UnackedFlattenIsNotSold
ok  	tellurion-broker/internal/gateway	0.057s
```

`-run '^TestAckGate'` 匹配 **5 条**（非空）；零匹配会打印 `no tests to run` 且不执行任何断言，故必须先列再跑。

## 2. 正向执行（真实输出）

```
$ go test ./internal/gateway -run '^TestAckGate' -count=1 -v
=== RUN   TestAckGate_NoAckIsNotAFill
--- PASS: TestAckGate_NoAckIsNotAFill (0.00s)
=== RUN   TestAckGate_ReplayDoesNotPromoteUnackedOrder
--- PASS: TestAckGate_ReplayDoesNotPromoteUnackedOrder (0.00s)
=== RUN   TestAckGate_RepeatedQueryAfterReconnectStaysUnknown
--- PASS: TestAckGate_RepeatedQueryAfterReconnectStaysUnknown (0.00s)
=== RUN   TestAckGate_KnownFailureIsNotUnknown
--- PASS: TestAckGate_KnownFailureIsNotUnknown (0.00s)
=== RUN   TestAckGate_UnackedFlattenIsNotSold
--- PASS: TestAckGate_UnackedFlattenIsNotSold (0.00s)
PASS
ok  	tellurion-broker/internal/gateway	0.053s
```

全量（仓根）：

```
gofmt -l .   → 空输出
go build ./...   EXIT=0
go vet ./...     EXIT=0
go test ./... -count=1 -coverprofile=<tmp>/broker-cover-v36.out
ok  tellurion-broker/cmd/brokergateway      18.9%
ok  tellurion-broker/internal/ackstore       4.8%（无 DSN，DB 腿 SKIP，与 AGENTS.md 基线一致）
ok  tellurion-broker/internal/gateway       91.5%（改前 90.2%）
ok  tellurion-broker/internal/gateway/lot  100.0%
ok  tellurion-broker/internal/httpapi       76.7%
ok  tellurion-broker/internal/reconcile     92.7%
go tool cover -func=<tmp>/broker-cover-v36.out | tail -1
total: (statements) 75.1%      ← 门阈值 73%（AGENTS.md §2）
```

## 3. 破坏验证（独立 `%TEMP%/broker-bv-v36` 副本，不污染仓）

| 变异 | 期望 | 实测 |
|---|---|---|
| M1 回执丢失判定失效：`if m.noAck != nil && m.noAck(req) {` → `if false && m.noAck != nil && m.noAck(req) {`（等于「没回 ACK 也照常成交」） | 5 条红 | **红 5/5** |
| 用工作树原文件逐字节还原（SHA256 `9CDDBCA5…9200` 一致）后复跑 | 5 条绿 | **绿 5/5**，`ok tellurion-broker/internal/gateway` |

变异后真实输出（节选）：

```
--- FAIL: TestAckGate_NoAckIsNotAFill (0.00s)
    ack_gate_test.go:34: err = <nil>, want ErrUnknownState
--- FAIL: TestAckGate_ReplayDoesNotPromoteUnackedOrder (0.00s)
    ack_gate_test.go:78: first call err = <nil>, want ErrUnknownState
--- FAIL: TestAckGate_RepeatedQueryAfterReconnectStaysUnknown (0.00s)
    ack_gate_test.go:119: PlaceOrder err = <nil>, want ErrUnknownState
--- FAIL: TestAckGate_KnownFailureIsNotUnknown (0.00s)
    ack_gate_test.go:185: unacked err = <nil>, want ErrUnknownState
--- FAIL: TestAckGate_UnackedFlattenIsNotSold (0.00s)
    ack_gate_test.go:211: unacknowledged sell must not be reported as sold: &{Sold:[{... Quantity:100 ...}] SoldTotal:100 ...}
```

## 4. 判据成立方式（对应 §2.2 V-36 的失败条件）

| 失败条件 | 机械判据 |
|---|---|
| ACK 缺失被当成成交 | `TestAckGate_NoAckIsNotAFill`：`PlaceOrder` 必须 `errors.Is(err, ErrUnknownState)` 且 **`ack == nil`**；`QueryFills` 为空、`QueryPositions` 为空、`QueryAccount` 现金/总资产不动的三项独立断言 |
| 未确认被当成「已受理」 | 同上：`ack == nil`（回 `OrderAck{Status: accepted}` 即红）；映射里 `Ack.Status == ""`（占位不许被洗成结论） |
| 重放把未确认推进成成交 | `TestAckGate_ReplayDoesNotPromoteUnackedOrder`：同 ID 同载荷重放 3 次仍 `unknown_state` + `nil` ack，占位不写 ack、零成交零持仓 |
| 重复查单把未确认推进成成交 | `TestAckGate_RepeatedQueryAfterReconnectStaysUnknown`：断连→重连后连续 `QueryOrder` 仍 `OrderUnknown`，且 `FilledQuantity` 为 0、`AvgFillPrice` 为 **nil**（2026-12-01 起均价是 `*float64`，未成交没有均价——nil 不是 0）；查单前后占位不变 |
| 「已知失败」与「不知道」被压成一个 | `TestAckGate_KnownFailureIsNotUnknown`：拒单 ⇒ `ErrOrderRejected` + 非 nil 回执；无回执 ⇒ `ErrUnknownState` + `nil` ack，且互不 `errors.Is` 匹配 |
| 未确认被报成已完成（清仓） | `TestAckGate_UnackedFlattenIsNotSold`：`Sold` 空 + `SoldTotal=0` + 进 `Skipped`，持仓原样 |

## 5. 未覆盖 / 边界（不冒充通过）

1. **`E-V36-2` 整体未通过**：账本侧 `TestAckChain`（core `pkg/ledger/ack.go`）未建，属 `I-V36.P5` **主体**，按设计**挂起**。归属 = `tellurion:docs/TASKS.md`；重开条件 = core 立 `I-V36.P5` 施工单并落 `pkg/ledger/ack.go`（ACK 形状若需跨仓共享，先由 `tellurion-contracts` 发版，本仓再升 pin 消费）。本报告只证明**通道边界**这一段成立。
2. **真实柜台未验证**：`XTPTrader` 仍是 fail-closed 骨架（`X6c` 挂起，`ADR-0003` / `ADR-0005`）；超时 / 丢包的真实表现与柜台可查窗口对「未确认」的收敛，随 `X6c`。
3. **Mock 的语义边界**：注入命中时不撮合、不写本地订单状态——表达的是「网关没拿到结论」，**不是**「柜台一定没执行」。真实世界里这一单可能已在柜台上，出口是查单 / 对账 / 人工介入（真钱不做自动补偿）。
4. **ACK 落账不做**：ADR-048 D4/D5 已裁唯一权威 = core `pkg/ledger`；本仓建 ACK 表即双主（`db-schema.md` §1/§4/§5）。`broker.order_acks` 仍是**回执幂等映射**，不是 ACK。
