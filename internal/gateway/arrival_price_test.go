package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"
)

// `arrival_price` 回带的判据（BROKER-V17-ARRIVAL-PRICE-PASSTHROUGH，ADR-048 D5）：
//
//   - 调用方**真实捕获**了到达价 ⇒ 通道逐字回带（OrderState.ArrivalPrice）；
//   - 未捕获（nil）⇒ 不写该键，**不得**拿成交价 / 收盘价 / 0 顶替；
//   - 显式给出非法值（0 / 负数 / 非有限）⇒ invalid_order，不发送、不占幂等位。
func pricePtr(v float64) *float64 { return &v }

func TestPlaceOrderEchoesCapturedArrivalPrice(t *testing.T) {
	m, _, _ := newMock(t, MockOptions{Cash: 5000})
	ctx := context.Background()

	req := marketReq("c-1")
	req.ArrivalPrice = pricePtr(10.25)
	if _, err := m.PlaceOrder(ctx, req); err != nil {
		t.Fatalf("PlaceOrder: %v", err)
	}

	state, err := m.QueryOrder(ctx, "c-1")
	if err != nil {
		t.Fatalf("QueryOrder: %v", err)
	}
	// 前置：这一单真的成交了（成交价 10 且 ≠ 到达价），否则下一条判据没有意义。
	if state.Status != OrderFilled || state.AvgFillPrice == nil || *state.AvgFillPrice != 10 {
		t.Fatalf("前置不成立，状态 = %+v", state)
	}
	if state.ArrivalPrice == nil || *state.ArrivalPrice != 10.25 {
		t.Fatalf("捕获价未逐字回带：%v", state.ArrivalPrice)
	}
	b, err := json.Marshal(state)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(b), `"arrival_price":10.25`) {
		t.Fatalf("wire 未写出捕获价：%s", b)
	}
	if strings.Contains(string(b), `"arrival_price":10,`) {
		t.Fatalf("到达价被成交价顶替：%s", b)
	}
}

// 柜台明确拒单时，捕获事实仍成立（到达价是调用方决策时点的观测，与柜台结论无关），
// 因此拒单状态的 OrderState 同样回带；判据同上：只透传，不推算。
func TestRejectedOrderStillEchoesCapturedArrivalPrice(t *testing.T) {
	m, _, _ := newMock(t, MockOptions{
		Cash: 5000,
		Reject: func(OrderRequest) (string, string) {
			return "invalid_order", "lot rule from counter"
		},
	})
	ctx := context.Background()

	req := marketReq("c-rej")
	req.ArrivalPrice = pricePtr(10.25)
	if _, err := m.PlaceOrder(ctx, req); !errors.Is(err, ErrOrderRejected) {
		t.Fatalf("err = %v, want ErrOrderRejected", err)
	}

	state, err := m.QueryOrder(ctx, "c-rej")
	if err != nil {
		t.Fatalf("QueryOrder: %v", err)
	}
	if state.Status != OrderRejected {
		t.Fatalf("状态 = %q", state.Status)
	}
	if state.ArrivalPrice == nil || *state.ArrivalPrice != 10.25 {
		t.Fatalf("拒单状态未回带捕获价：%v", state.ArrivalPrice)
	}
}

func TestPlaceOrderKeepsArrivalPriceAbsentWhenNotCaptured(t *testing.T) {
	m, _, _ := newMock(t, MockOptions{Cash: 5000})
	ctx := context.Background()

	if _, err := m.PlaceOrder(ctx, marketReq("c-1")); err != nil {
		t.Fatalf("PlaceOrder: %v", err)
	}
	state, err := m.QueryOrder(ctx, "c-1")
	if err != nil {
		t.Fatalf("QueryOrder: %v", err)
	}
	// 前置：这一单有成交价可用——若实现拿它冒充到达价，本用例必红。
	if state.Status != OrderFilled || state.AvgFillPrice == nil || *state.AvgFillPrice <= 0 {
		t.Fatalf("前置不成立，状态 = %+v", state)
	}
	if state.ArrivalPrice != nil {
		t.Fatalf("未捕获却写出了到达价：%v", *state.ArrivalPrice)
	}
	b, err := json.Marshal(state)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "arrival_price") {
		t.Fatalf("未捕获时不得写该键（更不得填 0 / 成交价）：%s", b)
	}
}

// 显式 0 能编解码，但**不是**合法到达价：报 invalid_order，而不是悄悄当「未覆盖」
// （静默吞掉调用方的错误会把「捕获到 0」这种脏数据洗白成缺值）。
func TestPlaceOrderRejectsIllegalArrivalPrice(t *testing.T) {
	cases := []struct {
		id    string
		price float64
	}{
		{"显式 0 不是合法到达价", 0},
		{"负值", -0.01},
		{"NaN", math.NaN()},
		{"+Inf", math.Inf(1)},
	}
	for _, c := range cases {
		t.Run(c.id, func(t *testing.T) {
			m, _, _ := newMock(t, MockOptions{Cash: 5000})
			ctx := context.Background()

			req := marketReq("c-bad")
			req.ArrivalPrice = pricePtr(c.price)
			ack, err := m.PlaceOrder(ctx, req)
			if !errors.Is(err, ErrInvalidOrder) {
				t.Fatalf("err = %v, want ErrInvalidOrder", err)
			}
			if ack != nil {
				t.Fatalf("非法入参不得回执：%+v", ack)
			}
			// 未发送、未占幂等位：查单只能给出「从未发送过该 ID」。
			if _, err := m.QueryOrder(ctx, "c-bad"); !errors.Is(err, ErrOrderNotFound) {
				t.Fatalf("非法入参却留下了痕迹：err = %v", err)
			}
			fills, err := m.QueryFills(ctx, "ACC-1", time.Time{})
			if err != nil {
				t.Fatalf("QueryFills: %v", err)
			}
			if len(fills) != 0 {
				t.Fatalf("非法入参却产生了成交：%+v", fills)
			}
		})
	}
}

// 载荷指纹只由参与下单的字段决定。arrival_price 是调用方侧观测（不透传给柜台），
// 且指纹是**持久化**判据（`broker.order_acks.request_fingerprint`）：把它算进去会让
// 升级前占位的订单在升级后被判成「同 ID 不同载荷」。
func TestArrivalPriceDoesNotChangeFingerprint(t *testing.T) {
	plain := marketReq("c-1")
	withPrice := marketReq("c-1")
	withPrice.ArrivalPrice = pricePtr(10.25)

	if Fingerprint(plain) != Fingerprint(withPrice) {
		t.Fatal("arrival_price 不得进入载荷指纹（指纹是跨版本持久化判据）")
	}
}

// 升级前占位的订单（只有指纹、没有回执）在升级后被重试时必须仍是 unknown_state。
// 若指纹把 arrival_price 算进去，这里会变成 duplicate_order——把「必须查单」的
// 唯一判据降级成「换个 ID 重发」，柜台就是两笔。
func TestArrivalPriceKeepsUnknownStateForOrdersReservedBeforeCapture(t *testing.T) {
	m, store, _ := newMock(t, MockOptions{Cash: 5000})
	ctx := context.Background()

	legacy := marketReq("c-legacy")
	if _, created, err := store.Reserve(ctx, "ACC-1", "c-legacy", Fingerprint(legacy)); err != nil || !created {
		t.Fatalf("Reserve: created=%v err=%v", created, err)
	}

	retry := legacy
	retry.ArrivalPrice = pricePtr(10.25)
	if _, err := m.PlaceOrder(ctx, retry); !errors.Is(err, ErrUnknownState) {
		t.Fatalf("err = %v, want ErrUnknownState（不得因带 arrival_price 变成 duplicate_order）", err)
	}
}

// 重放不重写捕获价：第一次的观测是既成事实，重放拿到的是原结论（不发送第二笔），
// 到达价也保持第一次的值，不被后来的重试覆盖。
func TestReplayDoesNotOverwriteArrivalPrice(t *testing.T) {
	m, _, _ := newMock(t, MockOptions{Cash: 5000})
	ctx := context.Background()

	first := marketReq("c-1")
	first.ArrivalPrice = pricePtr(10.25)
	if _, err := m.PlaceOrder(ctx, first); err != nil {
		t.Fatalf("PlaceOrder: %v", err)
	}

	again := marketReq("c-1")
	again.ArrivalPrice = pricePtr(11.5)
	ack, err := m.PlaceOrder(ctx, again)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if !ack.IdempotentReplay {
		t.Fatal("同载荷重放必须标 IdempotentReplay")
	}

	state, err := m.QueryOrder(ctx, "c-1")
	if err != nil {
		t.Fatalf("QueryOrder: %v", err)
	}
	if state.ArrivalPrice == nil || *state.ArrivalPrice != 10.25 {
		t.Fatalf("重放改写了捕获价：%v", state.ArrivalPrice)
	}
}

// 清仓单没有决策时点捕获（kill-switch 不是策略决策），不得凭空编一个到达价。
func TestEmergencyFlattenDoesNotInventArrivalPrice(t *testing.T) {
	m, _, _ := newMock(t, MockOptions{Cash: 5000})
	ctx := context.Background()
	m.SeedPosition("600000", 100, 10)

	result, err := m.EmergencyFlatten(ctx, "kill-switch")
	if err != nil {
		t.Fatalf("EmergencyFlatten: %v", err)
	}
	if len(result.Sold) != 1 {
		t.Fatalf("前置不成立：sold = %+v", result.Sold)
	}

	state, err := m.QueryOrder(ctx, result.Sold[0].ClientOrderID)
	if err != nil {
		t.Fatalf("QueryOrder: %v", err)
	}
	if state.ArrivalPrice != nil {
		t.Fatalf("清仓单不得编造到达价：%v", *state.ArrivalPrice)
	}
}
