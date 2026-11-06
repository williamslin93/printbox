package service

import (
	"errors"
	"sync"
	"time"
)

// 取件码探测防护。
//
// 取件码是 6 位纯数字，空间仅 100 万；若不限流，攻击者在店门口用脚本枚举
// 就能拿到别人的取件码并与他们的订单一起打印。这里做一个进程内滑动窗口：
//   - 每分钟最多 codeTryPerMin 次尝试
//   - 连续失败 codeFailBan 次，封禁该 IP codeBanDuration
//
// 为什么阈值不设更严：店里顾客多走同一个 WiFi / 商家路由器 NAT，
// 对外是同一个公网 IP。阈值过低会把「正常顾客」一起锁死，
// 那比被枚举更伤生意。20 次/分钟对打码的正常人是够用的，
// 对脚本来说 100 万空间也只能抽到沧海一粟。
//
// 进程重启后计数清空，属已知取舍：这是防脚本，不是防定向攻击。
const (
	codeTryPerMin = 20
	codeFailBan   = 30
	codeBanDur    = 5 * time.Minute
	codeWindowDur = time.Minute
)

type codeGuard struct {
	mu       sync.Mutex
	hits     map[string][]int64 // ip -> 窗口内尝试时间戳
	fails    map[string]int     // ip -> 连续失败次数
	bannedAt map[string]int64   // ip -> 封禁起始时间
	now      func() time.Time
}

var guard = &codeGuard{
	hits:     map[string][]int64{},
	fails:    map[string]int{},
	bannedAt: map[string]int64{},
	now:      time.Now,
}

// allow 判断该 IP 是否允许继续尝试；被限流时返回 false 与提示。
func (g *codeGuard) allow(ip string) (bool, string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	ts := now.Unix()

	if at, ok := g.bannedAt[ip]; ok {
		if now.Sub(time.Unix(at, 0)) < codeBanDur {
			return false, "尝试次数过多，请稍后再试或联系店员"
		}
		delete(g.bannedAt, ip)
		delete(g.fails, ip)
		delete(g.hits, ip)
	}

	// 滑动窗口：丢掉一分钟之前的记录
	list := g.hits[ip]
	cut := now.Add(-codeWindowDur).Unix()
	keep := list[:0]
	for _, t := range list {
		if t > cut {
			keep = append(keep, t)
		}
	}
	if len(keep) >= codeTryPerMin {
		g.hits[ip] = keep
		return false, "操作过于频繁，请稍等一分钟再试"
	}
	g.hits[ip] = append(keep, ts)
	return true, ""
}

// record 记录一次尝试结果。
// 命中正确的码视为「正常顾客」：清空该 IP 的失败计数与窗口占用，
// 避免同门店共用 Wi‑Fi（同公网 IP）时，个别人的误输把其他人一起限流。
func (g *codeGuard) record(ip string, hit bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if hit {
		delete(g.fails, ip)
		delete(g.hits, ip)
		return
	}
	g.fails[ip]++
	if g.fails[ip] >= codeFailBan {
		g.bannedAt[ip] = g.now().Unix()
		delete(g.fails, ip)
		delete(g.hits, ip)
	}
}

// reset 测试用：清空全部状态。
func (g *codeGuard) reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.hits = map[string][]int64{}
	g.fails = map[string]int{}
	g.bannedAt = map[string]int64{}
}

// CheckCodeAttempt 取件码尝试前的限流检查；不允许时返回错误提示。
// 由顾客侧取件/查询入口调用（router 层负责取 ClientIP）。
func (s *Service) CheckCodeAttempt(ip string) error {
	if ok, msg := guard.allow(ip); !ok {
		return errors.New(msg)
	}
	return nil
}

// RecordCodeAttempt 记录一次取件码尝试结果（hit=true 表示码有效）。
func (s *Service) RecordCodeAttempt(ip string, hit bool) {
	guard.record(ip, hit)
}
