# E-V17-3 · 对账差异分类与 TCA 发布闸（broker 腿）

- **判据**：`tellurion-docs:docs/design/v2-0-implementation-design.md` §1 表 `I-V17.P4`、§3 矩阵 `E-V17-3`
  ——「对账报告 / 差异未分类」；命令 `go test ./internal/reconcile -run TestReconcile -v`（broker）。
- **落点**：`tellurion-broker:internal/reconcile/reconcile.go`（既有七类差异，复用）+ 本次新增 `internal/reconcile/gate.go`（分类完整性判据 + 发布闸）+ `internal/reconcile/gate_test.go`。
- **裁决依据**：ADR-048 D4/D5（Accepted，2026-12-01）——逐笔分解与执行账本唯一权威归 core `pkg/ledger`，broker **不建执行账本镜像、只回传**；因此本仓的 V-17 职责边界 = 差异分类（本文件）+ 回传（见下方「未覆盖」）。
- **日期 / 取证环境**：2026-12-01，Windows + Go 1.26.11，无 `BROKER_TEST_DSN`（DB 腿按设计 SKIP）。
- **commit**：`git log --grep "I-V17-P4"`。

## 1. `-run` 真匹配证明（防「零匹配也 exit 0」）

```
$ go test ./internal/reconcile -run "^TestReconcile" -list ".*"
TestReconcile_EveryDiscrepancyIsClassified
TestReconcile_GateBlocksUntilDiscrepanciesResolved
TestReconcile_GateRejectsUnclassified
TestReconcile_ZeroDifferenceReportsNothing
TestReconcile_InjectedDriftFiresEachKind
TestReconcile_SeverityMapping
TestReconcile_ToleranceSuppressesNoise
TestReconcile_FailsLoudOnBadInput
TestReconcile_IsPureAndDeterministic
ok  	tellurion-broker/internal/reconcile	0.051s
```

`-run "^TestReconcile"` 匹配 **9 条**用例（非空），判据里的 `-run TestReconcile` 是它的前缀子集。

## 2. 正向执行（真实输出）

```
$ go test ./internal/reconcile -count=1 -cover -v -run "TestReconcile_(Gate|Every)"
--- PASS: TestReconcile_EveryDiscrepancyIsClassified (0.00s)
--- PASS: TestReconcile_GateBlocksUntilDiscrepanciesResolved (0.00s)
    --- PASS: .../零差异放行
    --- PASS: .../critical_拦发布
    --- PASS: .../warning_默认拦、显式放宽后放行
    --- PASS: .../info_不拦
--- PASS: TestReconcile_GateRejectsUnclassified (0.00s)
    --- PASS: .../kind_为空
    --- PASS: .../kind_不在词表
    --- PASS: .../severity_为空
    --- PASS: .../severity_不在词表
coverage: 88.5% of statements   ← 仅本组 -run 子集的覆盖率
```

全量：

```
$ go test ./... -count=1 -coverprofile=<tmp>/broker-cover.out
ok  tellurion-broker/internal/gateway        90.2%
ok  tellurion-broker/internal/gateway/lot   100.0%
ok  tellurion-broker/internal/httpapi        76.7%
ok  tellurion-broker/internal/reconcile      92.7%
ok  tellurion-broker/internal/ackstore        4.8%（无 DSN，DB 腿 SKIP，与 AGENTS.md 基线一致）
$ go tool cover -func=<tmp>/broker-cover.out | tail -1
total: (statements) 74.2%          ← 门阈值 73%（coveragegate），通过
```

`gofmt -l .` 空输出、`go vet ./...` EXIT=0。

## 3. 破坏验证（独立 `%TEMP%` 副本，不污染仓）

- 副本：`%TEMP%/broker-bv-i17p4`（`robocopy` 全量，排除 `.git`）。
- 变异：把 `gate.go` 的 `if !d.Kind.Valid() {` 改成 `if false && !d.Kind.Valid() {`（等于「未分类也放行」）。

```
=== 变异后（期望红）===
--- FAIL: TestReconcile_GateRejectsUnclassified (0.00s)
    --- FAIL: TestReconcile_GateRejectsUnclassified/kind_为空 (0.00s)
        gate_test.go:175: err = <nil>，应为 ErrDiscrepancyUnclassified
    --- FAIL: TestReconcile_GateRejectsUnclassified/kind_不在词表 (0.00s)
        gate_test.go:175: err = <nil>，应为 ErrDiscrepancyUnclassified
FAIL	tellurion-broker/internal/reconcile	0.110s   EXIT=1

=== 逐字节还原后（期望绿）===
ok  	tellurion-broker/internal/reconcile	0.147s   EXIT=0
```

## 4. 判据成立方式（对应 §1 表的失败条件）

| 失败条件 | 机械判据 |
|---|---|
| 差异未分类 | `GateForTCA` 对每条的 `kind` / `severity` 做词表校验，任一不在词表 → `ErrDiscrepancyUnclassified`（**整批拒绝**，不跳过坏条目）；`Counts` 合计必须等于差异条数（`TestReconcile_EveryDiscrepancyIsClassified` 断言） |
| 差异未处理禁止发布 TCA | `GateDecision.Publishable = len(Blocking)==0`；`Blocking` = 全部 critical + 严格口径下的 warning（`GatePolicy` 零值即严格；`AllowWarnings` 须显式打开）；info（如 `as_of_drift`）不拦 |

## 5. 未覆盖 / 边界（不冒充通过）

1. **真实 broker 侧 `QuerySettlement`**：随 `X6c` 挂起（ADR-0003 + 0005），本轮未做；本闸的输入仍来自快照对账，生产装配今天在 core 侧是「自己对自己」的自检形态（`dataflow.md` §2 第 14 条）。
2. **闸的消费方未接线**：`Publishable=false` 的阻断由 core 账本 / analytics 报告链执行；本仓只提供结论（留痕与告警归 risk，X3）。
3. **`arrival_price` 回传**：2026-12-01 已解除阻塞并施工完成 ✅ —— `tellurion-contracts v0.12.0` 增可选字段，本仓升 pin 后只透传（捕获才写键 / 未捕获不写键 / 显式 0 报 `invalid_order`）。原文与破坏验证见 [`docs/archive/tasks-archive-2026-12.md`](../../../docs/archive/tasks-archive-2026-12.md#BROKER-V17-ARRIVAL-PRICE-PASSTHROUGH)；本报告 §1 的对账判据不受影响（到达价属订单面，不进差异分类）。
4. **执行账本持久化不做**：ADR-048 D4/D5 已裁定唯一权威归 core `pkg/ledger`；本仓建表即双主（`db-schema.md` §1/§4/§5）。
