package gateway

import "errors"

// 14 个契约哨兵（docs/api-schema.md §2，一一对应 14 个 wire code）。
//
// 调用方只 `errors.Is` 这些哨兵；适配器私有错误（XTP 的 ErrOffline 等）必须在
// 适配器边界翻译成本表之一。本包不定义 wire code（网关不是 HTTP 服务）。
//
// 其中 `ErrLimitPriceRequired` / `ErrLimitPriceNotAllowed` 是 contracts `v0.17.0`
// （AD-1）引入的**可区分 400**：限价单缺价与市价单带价是两种不同的调用方错误，
// 压成同一个 `invalid_order` 会让调用方不知道该补价还是该去掉价。
var (
	// ErrOrderRejected 是柜台**明确**拒单且回执已拿到：不重试。
	// 与它同时返回的是非 nil 的 OrderAck{Status: rejected}（回执要留痕）。
	ErrOrderRejected = errors.New("broker: order rejected")
	// ErrUnknownState 是已发出但结果未知（超时 / 发送后断连）：**禁止重发**，
	// 只能 QueryOrder / 对账。
	ErrUnknownState = errors.New("broker: order state unknown")
	// ErrChannelDown 是未连接 / 熔断中 / 健康检查失败：不发送。
	ErrChannelDown = errors.New("broker: channel down")
	// ErrDuplicateOrder 是同 ClientOrderID、不同载荷：不发送，绝不发第二笔。
	ErrDuplicateOrder = errors.New("broker: duplicate client order id with different payload")
	// ErrOrderNotFound 是网关**能证明**从未发送过该 ID（不是「柜台侧不存在」）。
	ErrOrderNotFound = errors.New("broker: order not found")
	// ErrOrderNotCancelable 是已成交 / 已过期 / 已终态，不可撤。
	ErrOrderNotCancelable = errors.New("broker: order not cancelable")
	// ErrInvalidOrder 是参数不合法 / 违反申报数量规则：修参数后换新 ID 重提。
	ErrInvalidOrder = errors.New("broker: invalid order")
	// ErrLimitPriceRequired 是限价单**没有可用的委托价**（缺键 / `null` / 显式 `0` /
	// 负数 / 非有限）：契约 AD-1 的 `OrderRequest.Validate` 判据。未发送、未占幂等位。
	//
	// 与 `ErrLimitPriceNotAllowed` 分开是刻意的：两者都是 400，但调用方的修法相反
	// （一个要补价，一个要去价），笼统 `invalid_order` 会让调用方猜。
	ErrLimitPriceRequired = errors.New("broker: limit order requires a positive limit price")
	// ErrLimitPriceNotAllowed 是**市价单带了 `limit_price`**：契约 AD-1 的
	// `OrderRequest.Validate` 判据。静默忽略会让人以为有价格保护，所以拒；未发送。
	ErrLimitPriceNotAllowed = errors.New("broker: market order must not carry a limit price")
	// ErrRateLimited 是柜台限流，且**确定未送达**：退避后可用同一 ID 重试。
	ErrRateLimited = errors.New("broker: rate limited")
	// ErrNotSupported 是通道不支持该能力：**禁止**伪造成功形状。
	ErrNotSupported = errors.New("broker: not supported")
	// ErrAccountMismatch 是 accountID 不属于本通道：配置错误，fail-loud。
	ErrAccountMismatch = errors.New("broker: account mismatch")
	// ErrInsufficientBuyingPower 是柜台明确返回买力不足：不重试。
	ErrInsufficientBuyingPower = errors.New("broker: insufficient buying power")
	// ErrIdempotencyStoreUnavailable 是幂等映射（持久化）不可用：**不发送**。
	// 这是可用性事故，不是下单失败。
	ErrIdempotencyStoreUnavailable = errors.New("broker: idempotency store unavailable")
)
