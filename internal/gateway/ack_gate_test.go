package gateway

import (
	"context"
	"errors"
	"testing"
	"time"
)

// 本文件是 v2.0 `I-V36.P5`（**broker 腿**）/ `E-V36-2` 的门禁：
// 「柜台没回 ACK 时，不得把订单当成交」。
//
// 设计口径（`tellurion-docs:docs/design/v2-0-implementation-design.md` §2.2 V-36）：
// `I-V36.P5` 的落点是 core `pkg/ledger/ack.go`（ACK = 订单/持仓落账确认，
// **不复用** `broker.order_acks`）；本仓只钉**通道边界**这一段——
//   - 超时 / 丢包 / 重连后查单不确定 → 一律按未确认（`unknown_state`），
//     不许拿本地状态冒充成交，也不许当成「已受理」往上抛；
//   - 未确认要能与「已知失败」分开识别（两个 code，不压成一个）；
//   - 重放与重复查询不得把未确认推进成已成交。
//
// 跑法：`go test ./internal/gateway -run '^TestAckGate' -v`

// noAckFor 只让指定 `ClientOrderID` 丢回执，其余单正常成交。
func noAckFor(clientOrderID string) func(OrderRequest) bool {
	return func(req OrderRequest) bool { return req.ClientOrderID == clientOrderID }
}

func TestAckGate_NoAckIsNotAFill(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newMock(t, MockOptions{Cash: 5000, NoAck: noAckFor("c-unacked")})

	ack, err := m.PlaceOrder(ctx, marketReq("c-unacked"))
	if !errors.Is(err, ErrUnknownState) {
		t.Fatalf("err = %v, want ErrUnknownState", err)
	}
	if ack != nil {
		t.Fatalf("no acknowledgement must not be reported as accepted/filled: %+v", ack)
	}

	// 映射里只能是占位：一旦落进一个 ack，重放就会把「不知道」洗成结论。
	rec, found, err := store.Load(ctx, "ACC-1", "c-unacked")
	if err != nil || !found {
		t.Fatalf("Load = (found=%v, err=%v)", found, err)
	}
	if rec.Ack.Status != "" {
		t.Fatalf("placeholder must stay without ack, got status %q", rec.Ack.Status)
	}

	// 无回执 ⇒ 没有成交、没有持仓、现金不动。
	fills, err := m.QueryFills(ctx, "ACC-1", time.Time{})
	if err != nil {
		t.Fatalf("QueryFills: %v", err)
	}
	if len(fills) != 0 {
		t.Fatalf("unacknowledged order must not become a fill: %+v", fills)
	}
	positions, err := m.QueryPositions(ctx, "ACC-1")
	if err != nil {
		t.Fatalf("QueryPositions: %v", err)
	}
	if len(positions) != 0 {
		t.Fatalf("unacknowledged order must not create a position: %+v", positions)
	}
	snap, err := m.QueryAccount(ctx, "ACC-1")
	if err != nil {
		t.Fatalf("QueryAccount: %v", err)
	}
	if snap.Cash.Total != 5000 || snap.TotalAssets != 5000 {
		t.Fatalf("cash must not move on an unacknowledged order: %+v", snap)
	}
}

func TestAckGate_ReplayDoesNotPromoteUnackedOrder(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newMock(t, MockOptions{Cash: 5000, NoAck: noAckFor("c-unacked")})

	if _, err := m.PlaceOrder(ctx, marketReq("c-unacked")); !errors.Is(err, ErrUnknownState) {
		t.Fatalf("first call err = %v, want ErrUnknownState", err)
	}
	// 同 ID 同载荷反复重放：结论只能是「仍未知」，不得变成受理/成交。
	for i := 0; i < 3; i++ {
		ack, err := m.PlaceOrder(ctx, marketReq("c-unacked"))
		if !errors.Is(err, ErrUnknownState) {
			t.Fatalf("replay #%d err = %v, want ErrUnknownState", i+1, err)
		}
		if ack != nil {
			t.Fatalf("replay #%d must not return an ack: %+v", i+1, ack)
		}
	}

	rec, found, err := store.Load(ctx, "ACC-1", "c-unacked")
	if err != nil || !found {
		t.Fatalf("Load = (found=%v, err=%v)", found, err)
	}
	if rec.Ack.Status != "" {
		t.Fatalf("replay must not write an ack into the placeholder, got %q", rec.Ack.Status)
	}
	fills, err := m.QueryFills(ctx, "ACC-1", time.Time{})
	if err != nil {
		t.Fatalf("QueryFills: %v", err)
	}
	if len(fills) != 0 {
		t.Fatalf("replay must not create a fill: %+v", fills)
	}
	positions, err := m.QueryPositions(ctx, "ACC-1")
	if err != nil {
		t.Fatalf("QueryPositions: %v", err)
	}
	if len(positions) != 0 {
		t.Fatalf("replay must not create a position: %+v", positions)
	}
}

func TestAckGate_RepeatedQueryAfterReconnectStaysUnknown(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newMock(t, MockOptions{Cash: 5000, NoAck: noAckFor("c-unacked")})

	if _, err := m.PlaceOrder(ctx, marketReq("c-unacked")); !errors.Is(err, ErrUnknownState) {
		t.Fatalf("PlaceOrder err = %v, want ErrUnknownState", err)
	}

	// 断连再重连：查单口径不变（重连不产生新的柜台结论）。
	m.Disconnect()
	m.Connect()

	for i := 0; i < 3; i++ {
		state, err := m.QueryOrder(ctx, "c-unacked")
		if err != nil {
			t.Fatalf("QueryOrder #%d: %v", i+1, err)
		}
		if state.Status != OrderUnknown {
			t.Fatalf("QueryOrder #%d status = %q, want unknown", i+1, state.Status)
		}
		// 未确认不得携带任何成交事实：均价是 nil（不是 0——0 与「未成交」不能同形，
		// contracts v0.17.0 AD-2 已把它变成指针）。
		if state.FilledQuantity != 0 || state.AvgFillPrice != nil {
			t.Fatalf("QueryOrder #%d must not carry fill facts: %+v", i+1, state)
		}
	}

	// 查单只读：不得顺手把占位补成结论。
	rec, found, err := store.Load(ctx, "ACC-1", "c-unacked")
	if err != nil || !found {
		t.Fatalf("Load = (found=%v, err=%v)", found, err)
	}
	if rec.Ack.Status != "" {
		t.Fatalf("query must not write an ack, got %q", rec.Ack.Status)
	}
	fills, err := m.QueryFills(ctx, "ACC-1", time.Time{})
	if err != nil {
		t.Fatalf("QueryFills: %v", err)
	}
	if len(fills) != 0 {
		t.Fatalf("repeat queries must not produce a fill: %+v", fills)
	}
}

// 「已知失败」与「不知道」必须是两个可机械区分的结论：前者带回执（留痕），
// 后者 ack 为 nil、只给处置口径；把两者压成一个失败，上游就没法判断
// 「这笔一定没成」还是「这笔可能已经在柜台上」。
func TestAckGate_KnownFailureIsNotUnknown(t *testing.T) {
	ctx := context.Background()
	m, _, _ := newMock(t, MockOptions{
		Cash:  5000,
		NoAck: noAckFor("c-unacked"),
		Reject: func(req OrderRequest) (string, string) {
			if req.ClientOrderID == "c-rejected" {
				return "risk_blocked", "blocked by the counter"
			}
			return "", ""
		},
	})

	ack, err := m.PlaceOrder(ctx, marketReq("c-rejected"))
	if !errors.Is(err, ErrOrderRejected) {
		t.Fatalf("rejected err = %v, want ErrOrderRejected", err)
	}
	if ack == nil || ack.Status != OrderRejected || ack.Code != "risk_blocked" {
		t.Fatalf("known failure must carry its ack: %+v", ack)
	}
	if errors.Is(err, ErrUnknownState) {
		t.Fatal("known failure must not be reported as unknown_state")
	}

	ack, err = m.PlaceOrder(ctx, marketReq("c-unacked"))
	if !errors.Is(err, ErrUnknownState) {
		t.Fatalf("unacked err = %v, want ErrUnknownState", err)
	}
	if ack != nil {
		t.Fatalf("unknown must not carry an ack: %+v", ack)
	}
	for _, other := range []error{ErrOrderRejected, ErrOrderNotFound, ErrInsufficientBuyingPower} {
		if errors.Is(err, other) {
			t.Fatalf("unacked err = %v must not match %v", err, other)
		}
	}
}

// 清仓只报「真实提交并确认」的成交：没回 ACK 的卖出不得进 Sold。
func TestAckGate_UnackedFlattenIsNotSold(t *testing.T) {
	ctx := context.Background()
	m, _, _ := newMock(t, MockOptions{
		Cash:  5000,
		NoAck: func(req OrderRequest) bool { return req.Side == SideSell },
	})
	m.SeedPosition("600000", 100, 10)

	result, err := m.EmergencyFlatten(ctx, "risk")
	if err != nil {
		t.Fatalf("EmergencyFlatten: %v", err)
	}
	if result.SoldTotal != 0 || len(result.Sold) != 0 {
		t.Fatalf("unacknowledged sell must not be reported as sold: %+v", result)
	}
	if len(result.Skipped) != 1 {
		t.Fatalf("unacknowledged sell must be skipped: %+v", result)
	}

	positions, err := m.QueryPositions(ctx, "ACC-1")
	if err != nil {
		t.Fatalf("QueryPositions: %v", err)
	}
	if len(positions) != 1 || positions[0].Quantity != 100 {
		t.Fatalf("position must stay untouched: %+v", positions)
	}
}
