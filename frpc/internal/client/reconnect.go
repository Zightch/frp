package client

import "time"

// reconnectDelay 是登录失败后启动下一次尝试的固定间隔。
//
// 不做指数退避：每次失败后起一个一次性定时器，5s 后再试；连接成功即结束，
// 下次断线重新从 5s 开始。这样常驻客户端的重连节奏可预期，也不会因为长时间
// 断线把重试周期拉到分钟级。
const reconnectDelay = 5 * time.Second
