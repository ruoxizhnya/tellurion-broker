package reconcile

import (
	"errors"
	"testing"
	"time"

	"tellurion-broker/internal/gateway"
)

// driftAllKinds 构造一对快照，一次覆盖全部七类差异。
func driftAllKinds() (*gateway.AccountSnapshot, *gateway.AccountSnapshot) {
	local := snapshot("A1",
		pos("600000.SH", 100, 12000), // 数量偏差
		pos("000001.SZ", 200, 3000),  // 券商缺失（鬼单）
		pos("600519.SH", 10, 1000),   // 市值偏差
	)
	broker := snapshot("A1",
		pos("600000.SH", 99, 12000),
		pos("600519.SH", 10, 1100),
		pos("002594.SZ", 5, 500), // 本地缺失（漏单）
	)
	broker.Cash.Total -= 100                        // 资金偏差
	broker.Fees.Commission += 5                     // 费用偏差
	broker.AsOf = broker.AsOf.Add(-5 * time.Minute) // 时间漂移
	return local, broker
}

// TestReconcile_EveryDiscrepancyIsClassified 钉住「差异未分类」这条失败条件的正面：
// Reconcile 产出的每条差异都必须带词表内的 kind、severity 与定性说明。
func TestReconcile_EveryDiscrepancyIsClassified(t *testing.T) {
	local, broker := driftAllKinds()
	got, err := Reconcile(local, broker, cfg())
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	seen := map[Kind]bool{}
	for i, d := range got {
		if !d.Kind.Valid() {
			t.Fatalf("差异[%d] 的 kind=%q 不在词表内（差异未分类）", i, d.Kind)
		}
		if !d.Severity.Valid() {
			t.Fatalf("差异[%d]（%s）的 severity=%q 不在词表内", i, d.Kind, d.Severity)
		}
		if d.Note == "" {
			t.Fatalf("差异[%d]（%s）缺少定性说明", i, d.Kind)
		}
		if !d.DetectedAt.Equal(at) {
			t.Fatalf("差异[%d] 的 DetectedAt=%s，应为注入时钟 %s", i, d.DetectedAt, at)
		}
		seen[d.Kind] = true
	}
	for _, kind := range knownKinds {
		if !seen[kind] {
			t.Fatalf("夹具没有触发 %q，本用例的覆盖不成立（已触发 %v）", kind, kinds(got))
		}
	}

	// 分类齐全的差异照样可能拦发布：这里有 critical。
	decision, err := GateForTCA(got, GatePolicy{})
	if err != nil {
		t.Fatalf("gate: %v", err)
	}
	if decision.Publishable {
		t.Fatal("存在 critical 差异时不得放行 TCA 发布")
	}
	sum := 0
	for _, c := range decision.Counts {
		sum += c.Count
	}
	if sum != len(got) {
		t.Fatalf("分类计数合计 %d ≠ 差异条数 %d（有差异没被归类）", sum, len(got))
	}
}

// TestReconcile_GateBlocksUntilDiscrepanciesResolved 钉住「差异未处理禁止发布 TCA」：
// 严格口径下 critical / warning 拦发布，info 不拦；AllowWarnings 只能显式放宽 warning。
func TestReconcile_GateBlocksUntilDiscrepanciesResolved(t *testing.T) {
	clean := snapshot("A1", pos("600000.SH", 100, 12000))
	t.Run("零差异放行", func(t *testing.T) {
		diffs, err := Reconcile(clean, snapshot("A1", pos("600000.SH", 100, 12000)), cfg())
		if err != nil {
			t.Fatalf("reconcile: %v", err)
		}
		decision, err := GateForTCA(diffs, GatePolicy{})
		if err != nil {
			t.Fatalf("gate: %v", err)
		}
		if !decision.Publishable || len(decision.Blocking) != 0 || len(decision.Counts) != 0 {
			t.Fatalf("零差异应放行且无计数，得到 %+v", decision)
		}
		if decision.Blocking == nil || decision.Counts == nil {
			t.Fatal("空结果必须是空切片（不是 nil），否则报告序列化不稳定")
		}
	})

	t.Run("critical 拦发布", func(t *testing.T) {
		local := snapshot("A1", pos("600000.SH", 100, 12000), pos("000001.SZ", 200, 3000))
		diffs, err := Reconcile(local, snapshot("A1", pos("600000.SH", 100, 12000)), cfg())
		if err != nil {
			t.Fatalf("reconcile: %v", err)
		}
		decision, err := GateForTCA(diffs, GatePolicy{AllowWarnings: true})
		if err != nil {
			t.Fatalf("gate: %v", err)
		}
		if decision.Publishable {
			t.Fatal("critical 差异即便允许 warning 也必须拦发布")
		}
		if len(decision.Blocking) != 1 || decision.Blocking[0].Kind != KindMissingBroker {
			t.Fatalf("blocking = %+v，应只有一条 missing_broker", decision.Blocking)
		}
	})

	t.Run("warning 默认拦、显式放宽后放行", func(t *testing.T) {
		broker := snapshot("A1", pos("600000.SH", 100, 12000))
		broker.Cash.Total -= 100 // warning
		diffs, err := Reconcile(snapshot("A1", pos("600000.SH", 100, 12000)), broker, cfg())
		if err != nil {
			t.Fatalf("reconcile: %v", err)
		}
		strict, err := GateForTCA(diffs, GatePolicy{})
		if err != nil {
			t.Fatalf("gate: %v", err)
		}
		if strict.Publishable {
			t.Fatal("零值策略必须按严格口径拦 warning")
		}
		relaxed, err := GateForTCA(diffs, GatePolicy{AllowWarnings: true})
		if err != nil {
			t.Fatalf("gate: %v", err)
		}
		if !relaxed.Publishable {
			t.Fatalf("显式放宽 warning 后应放行，得到 %+v", relaxed)
		}
		if len(relaxed.Counts) != 1 || relaxed.Counts[0] != (KindCount{Kind: KindCash, Count: 1}) {
			t.Fatalf("counts = %+v，应为 cash×1", relaxed.Counts)
		}
	})

	t.Run("info 不拦", func(t *testing.T) {
		broker := snapshot("A1", pos("600000.SH", 100, 12000))
		broker.AsOf = broker.AsOf.Add(-5 * time.Minute) // info
		diffs, err := Reconcile(snapshot("A1", pos("600000.SH", 100, 12000)), broker, cfg())
		if err != nil {
			t.Fatalf("reconcile: %v", err)
		}
		decision, err := GateForTCA(diffs, GatePolicy{})
		if err != nil {
			t.Fatalf("gate: %v", err)
		}
		if !decision.Publishable || len(decision.Blocking) != 0 {
			t.Fatalf("info 不构成差异，应放行，得到 %+v", decision)
		}
	})
}

// TestReconcile_GateRejectsUnclassified 钉住「差异未分类」这条失败条件的反面：
// 外部回传/旧版本差异缺 kind 或 severity 时必须报错，且不得给出可用的发布结论。
func TestReconcile_GateRejectsUnclassified(t *testing.T) {
	cases := []struct {
		name string
		diff Discrepancy
	}{
		{name: "kind 为空", diff: Discrepancy{Severity: SeverityCritical}},
		{name: "kind 不在词表", diff: Discrepancy{Kind: "ghost_order", Severity: SeverityCritical}},
		{name: "severity 为空", diff: Discrepancy{Kind: KindCash}},
		{name: "severity 不在词表", diff: Discrepancy{Kind: KindCash, Severity: "fatal"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			decision, err := GateForTCA([]Discrepancy{tc.diff}, GatePolicy{})
			if !errors.Is(err, ErrDiscrepancyUnclassified) {
				t.Fatalf("err = %v，应为 ErrDiscrepancyUnclassified", err)
			}
			if decision.Publishable || decision.Blocking != nil || decision.Counts != nil {
				t.Fatalf("分类失败时不得返回可用结论，得到 %+v", decision)
			}
		})
	}

	// 合规差异混入一条未分类：整批拒绝，不能只跳过坏的那条。
	good := Discrepancy{Kind: KindFee, Severity: SeverityInfo, Note: "费用偏差"}
	if _, err := GateForTCA([]Discrepancy{good, {Kind: ""}}, GatePolicy{}); !errors.Is(err, ErrDiscrepancyUnclassified) {
		t.Fatalf("混入未分类差异应整批拒绝，err = %v", err)
	}
}
