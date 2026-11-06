package service

import (
	"testing"
	"time"
)

// TestCodeGuardWindow 一分钟内超过上限后拒绝。
func TestCodeGuardWindow(t *testing.T) {
	guard.reset()
	base := time.Unix(1_700_000_000, 0)
	guard.now = func() time.Time { return base }
	defer func() { guard.now = time.Now; guard.reset() }()

	for i := 0; i < codeTryPerMin; i++ {
		if ok, _ := guard.allow("1.2.3.4"); !ok {
			t.Fatalf("第 %d 次尝试被误拒", i+1)
		}
	}
	if ok, msg := guard.allow("1.2.3.4"); ok {
		t.Fatal("第 11 次尝试应被限流，实际放行")
	} else if msg == "" {
		t.Fatal("限流时应返回提示文案")
	}

	// 其他 IP 不受影响
	if ok, _ := guard.allow("5.6.7.8"); !ok {
		t.Fatal("其他 IP 不应被牵连")
	}

	// 一分钟窗口滑过后恢复
	guard.now = func() time.Time { return base.Add(61 * time.Second) }
	if ok, _ := guard.allow("1.2.3.4"); !ok {
		t.Fatal("窗口滑过后应恢复放行")
	}
}

// TestCodeGuardBan 连续失败达到阈值后封禁，且封禁期内不放行。
func TestCodeGuardBan(t *testing.T) {
	guard.reset()
	base := time.Unix(1_700_000_000, 0)
	cur := base
	guard.now = func() time.Time { return cur }
	defer func() { guard.now = time.Now; guard.reset() }()

	ip := "9.9.9.9"
	for i := 0; i < codeFailBan; i++ {
		// 每次推进 7 秒，避免先被分钟窗口限流，专测失败封禁逻辑
		cur = base.Add(time.Duration(i) * 7 * time.Second)
		guard.allow(ip)
		guard.record(ip, false)
	}
	cur = base.Add(time.Duration(codeFailBan) * 7 * time.Second)
	if ok, _ := guard.allow(ip); ok {
		t.Fatal("连续失败达到阈值后应封禁")
	}

	// 封禁到期后恢复
	cur = cur.Add(codeBanDur + time.Second)
	if ok, _ := guard.allow(ip); !ok {
		t.Fatal("封禁到期后应恢复放行")
	}
}

// TestCodeGuardHitClearsWindow 命中正确的码会清空窗口占用，
// 避免同门店共用公网 IP 时被个别误输牵连。
func TestCodeGuardHitClearsWindow(t *testing.T) {
	guard.reset()
	base := time.Unix(1_700_000_000, 0)
	guard.now = func() time.Time { return base }
	defer func() { guard.now = time.Now; guard.reset() }()

	ip := "8.8.8.8"
	for i := 0; i < codeTryPerMin; i++ {
		if ok, _ := guard.allow(ip); !ok {
			t.Fatalf("第 %d 次被误拒", i+1)
		}
	}
	if ok, _ := guard.allow(ip); ok {
		t.Fatal("超限后应被拒")
	}
	guard.record(ip, true) // 有人输对了
	if ok, _ := guard.allow(ip); !ok {
		t.Fatal("命中正确码后应清空窗口，恢复放行")
	}
}

// TestCodeGuardHitResets 命中正确的码后清空失败计数。
func TestCodeGuardHitResets(t *testing.T) {
	guard.reset()
	cur := time.Unix(1_700_000_000, 0)
	guard.now = func() time.Time { return cur }
	defer func() { guard.now = time.Now; guard.reset() }()

	ip := "7.7.7.7"
	for i := 0; i < codeFailBan-1; i++ {
		cur = cur.Add(7 * time.Second)
		guard.allow(ip)
		guard.record(ip, false)
	}
	guard.record(ip, true) // 命中后应清零
	if guard.fails[ip] != 0 {
		t.Fatalf("命中后失败计数应清零，实际 %d", guard.fails[ip])
	}
}
