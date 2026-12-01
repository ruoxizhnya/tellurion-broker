package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"tellurion-broker/internal/gateway"
)

// `arrival_price` 的 HTTP 面判据（BROKER-V17-ARRIVAL-PRICE-PASSTHROUGH）：
// 报文只做透传——有捕获就带键回合，没有就不写键，显式 0 不当作「到达价为零」。
func TestArrivalPriceRoundTripsOverHTTP(t *testing.T) {
	srv, _ := newTestServer(t)

	status, body := doJSON(t, srv, http.MethodPost, "/api/broker/orders",
		`{"client_order_id":"c-arr","account_id":"ACC-1","symbol":"600000","side":"buy","order_type":"market","quantity":100,"arrival_price":10.25}`,
		"secret")
	if status != http.StatusOK {
		t.Fatalf("place status = %d, body = %s", status, body)
	}

	status, body = doJSON(t, srv, http.MethodGet, "/api/broker/orders/c-arr", "", "")
	if status != http.StatusOK {
		t.Fatalf("query status = %d, body = %s", status, body)
	}
	var state gateway.OrderState
	if err := json.Unmarshal(body, &state); err != nil {
		t.Fatalf("decode state: %v (%s)", err, body)
	}
	if state.ArrivalPrice == nil || *state.ArrivalPrice != 10.25 {
		t.Fatalf("捕获价未回合：%v (%s)", state.ArrivalPrice, body)
	}
	// 前置：这一单有成交价（10）且与到达价不同——回带值不是成交价顶替来的。
	if state.AvgFillPrice == nil || *state.AvgFillPrice != 10 {
		t.Fatalf("前置不成立，成交价 = %v (%s)", state.AvgFillPrice, body)
	}
	if !strings.Contains(string(body), `"arrival_price":10.25`) {
		t.Fatalf("wire 未写出捕获价：%s", body)
	}
}

// 未捕获时查单响应里**不得**出现该键：这是「缺值记未覆盖、不填 0」在 wire 上的判据，
// 也是 v0.11.0 报文逐字节不变的回归点（键集合仍与收编前一致）。
func TestAbsentArrivalPriceKeepsKeyOutOfWire(t *testing.T) {
	srv, _ := newTestServer(t)

	status, body := doJSON(t, srv, http.MethodPost, "/api/broker/orders",
		`{"client_order_id":"c-noarr","account_id":"ACC-1","symbol":"600000","side":"buy","order_type":"market","quantity":100}`,
		"secret")
	if status != http.StatusOK {
		t.Fatalf("place status = %d, body = %s", status, body)
	}

	status, body = doJSON(t, srv, http.MethodGet, "/api/broker/orders/c-noarr", "", "")
	if status != http.StatusOK {
		t.Fatalf("query status = %d, body = %s", status, body)
	}
	if strings.Contains(string(body), "arrival_price") {
		t.Fatalf("未捕获却写出了该键：%s", body)
	}
	assertKeys(t, body,
		"client_order_id", "broker_order_id", "status", "filled_quantity",
		"avg_fill_price", "remaining_quantity", "last_update")
}

// 显式 `arrival_price: 0` 可编解码，但不是合法到达价：400 invalid_order，
// 不得静默按「未覆盖」处理（那会把调用方的脏数据洗白）。
func TestExplicitZeroArrivalPriceIsRejectedOverHTTP(t *testing.T) {
	srv, mock := newTestServer(t)

	status, body := doJSON(t, srv, http.MethodPost, "/api/broker/orders",
		`{"client_order_id":"c-zero","account_id":"ACC-1","symbol":"600000","side":"buy","order_type":"market","quantity":100,"arrival_price":0}`,
		"secret")
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body = %s", status, body)
	}
	if !strings.Contains(string(body), `"code":"invalid_order"`) {
		t.Fatalf("code 不是 invalid_order：%s", body)
	}

	// 未发送、未占幂等位。
	if _, err := mock.QueryOrder(t.Context(), "c-zero"); err == nil {
		t.Fatal("非法入参被受理了")
	}
}
