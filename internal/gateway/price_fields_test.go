package gateway

// contracts v0.17.0（AD-1 / AD-2）在 broker 侧的三条判据：
//
//  1. 指纹**不随指针化改变**：它是 `broker.order_acks.request_fingerprint` 的
//     持久化判据，升级前占位的订单重试时必须仍判「同载荷」（否则 unknown_state
//     会被降级成 duplicate_order，调用方换 ID 重发 = 柜台第二笔）；
//  2. 网关**产生的每一种 OrderState** 都满足契约 `OrderState.Validate`
//     ——「成交才有均价、其余必须 nil」不是只在入参上校验一次，输出面也要成立；
//  3. 有委托价 ≠ 有成交价：限价单停在 accepted 时均价必须是 nil（不是 0）。

import (
	"context"
	"testing"
)

// 升级前的指纹字节（contracts v0.12.0：`LimitPrice float64` 值类型）：
//
//	市价单：`["c-1","ACC-1","600000","buy","market",100,0]`（缺价在值类型下就是 0）
//	限价单：`["c-2","ACC-1","600000","buy","limit",100,9.5]`
//
// 两个 sha256 是**升级前实测**的持久化值：这里钉的不是「当前实现怎么算」，
// 而是「数据库里已经存着的那些指纹仍然能对上」。
func TestFingerprintStableAcrossLimitPricePointerMigration(t *testing.T) {
	limit := marketReq("c-2")
	limit.OrderType = OrderLimit
	limit.LimitPrice = pricePtr(9.5)

	cases := []struct {
		name string
		req  OrderRequest
		want string
	}{
		{"市价单缺价（nil 归一成 0）", marketReq("c-1"), "463856bc361b77be22a8380e95b5899730e0725f294b11e557c10dcd9b23818c"},
		{"限价单带价", limit, "d40085a53b976c27420418ce4253627cbf9b1d16afb4bfe7496d53dd75c539c2"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Fingerprint(c.req); got != c.want {
				t.Fatalf("指纹 = %s, want %s（升级前占位的订单会因此被判成 duplicate_order）", got, c.want)
			}
		})
	}
}

// 网关产生的每种状态都必须过契约的交叉校验（AD-2）：
// 只有 partially_filled / filled 带 >0 的均价，其余一律 nil。
func TestProducedOrderStatesSatisfyContractValidate(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newMock(t, MockOptions{
		Cash: 5000,
		Reject: func(req OrderRequest) (string, string) {
			if req.Quantity == 300 {
				return "price_above_limit_up", "counter rejected"
			}
			return "", ""
		},
	})

	if _, err := m.PlaceOrder(ctx, marketReq("c-filled")); err != nil {
		t.Fatalf("PlaceOrder(filled): %v", err)
	}
	limit := marketReq("c-limit")
	limit.OrderType = OrderLimit
	limit.LimitPrice = pricePtr(9.5)
	if _, err := m.PlaceOrder(ctx, limit); err != nil {
		t.Fatalf("PlaceOrder(limit): %v", err)
	}
	rejected := marketReq("c-rejected")
	rejected.Quantity = 300
	if _, err := m.PlaceOrder(ctx, rejected); err == nil {
		t.Fatal("前置不成立：拒单没有报错")
	}
	if _, err := m.CancelOrder(ctx, CancelRequest{ClientOrderID: "c-limit"}); err != nil {
		t.Fatalf("CancelOrder: %v", err)
	}
	// 只有占位、没有回执（回执丢失 / 另一进程占位）→ unknown。
	if _, created, err := store.Reserve(ctx, "ACC-1", "c-unknown", Fingerprint(marketReq("c-unknown"))); err != nil || !created {
		t.Fatalf("Reserve: created=%v err=%v", created, err)
	}

	ids := []string{"c-filled", "c-limit", "c-rejected", "c-unknown"}
	seen := map[OrderStatus]bool{}
	for _, id := range ids {
		state, err := m.QueryOrder(ctx, id)
		if err != nil {
			t.Fatalf("QueryOrder(%s): %v", id, err)
		}
		seen[state.Status] = true
		if err := state.Validate(); err != nil {
			t.Fatalf("%s（%s）违反契约 AD-2：%v（%+v）", id, state.Status, err, state)
		}
	}

	// 覆盖度前置：四种状态都真的出现过，否则上面的断言可能只是空转。
	for _, want := range []OrderStatus{OrderFilled, OrderCancelled, OrderRejected, OrderUnknown} {
		if !seen[want] {
			t.Fatalf("前置不成立：没有产生 %q 状态（seen=%v）", want, seen)
		}
	}
}

// 有委托价 ≠ 有成交价：限价单停在 accepted（Mock 不对限价单撮合）时，
// 均价必须是 nil —— 0 会被下游当成成本价参与计算（AD-2 的原话）。
func TestLimitPriceIsNotAnAverageFillPrice(t *testing.T) {
	ctx := context.Background()
	m, _, _ := newMock(t, MockOptions{Cash: 5000})

	limit := marketReq("c-limit")
	limit.OrderType = OrderLimit
	limit.LimitPrice = pricePtr(9.5)
	if _, err := m.PlaceOrder(ctx, limit); err != nil {
		t.Fatalf("PlaceOrder: %v", err)
	}

	state, err := m.QueryOrder(ctx, "c-limit")
	if err != nil {
		t.Fatalf("QueryOrder: %v", err)
	}
	if state.Status != OrderAccepted {
		t.Fatalf("前置不成立：status = %q", state.Status)
	}
	if state.FilledQuantity != 0 || state.AvgFillPrice != nil {
		t.Fatalf("未成交却带了成交事实：%+v", state)
	}
}
