package cache

import (
	"testing"
	"time"

	"github.com/ZebraOps/zebra-gateway/internal/types"
)

func sampleAuth(user string) *types.RBACAuthData {
	return &types.RBACAuthData{
		UserID:   1,
		UserName: user,
		Permissions: types.RBACPermissions{
			All:       true,
			Functions: []types.RBACFunction{{Method: "GET", URI: "/rbac/groups"}},
		},
	}
}

func TestSetGetDelete(t *testing.T) {
	c := New(60)

	if _, ok := c.Get("u1"); ok {
		t.Fatal("空缓存不应命中")
	}

	data := sampleAuth("alice")
	c.Set("u1", data)

	got, ok := c.Get("u1")
	if !ok {
		t.Fatal("Set 之后应命中")
	}
	if got != data {
		t.Fatalf("Get 返回的不是同一指针: %p vs %p", got, data)
	}
	if got.UserName != "alice" || !got.Permissions.All {
		t.Fatalf("缓存内容被破坏: %+v", got)
	}

	// key 前缀隔离：不同用户互不影响
	if _, ok := c.Get("auth:u1"); ok {
		t.Fatal("缓存 key 不应与 userID 直接相同")
	}

	c.Delete("u1")
	if _, ok := c.Get("u1"); ok {
		t.Fatal("Delete 之后不应命中")
	}
	// 删除不存在的 key 不应 panic
	c.Delete("nobody")
}

func TestTTLExpiry(t *testing.T) {
	c := New(1)
	c.Set("u1", sampleAuth("alice"))

	if _, ok := c.Get("u1"); !ok {
		t.Fatal("TTL 内应命中")
	}

	time.Sleep(1100 * time.Millisecond)

	if _, ok := c.Get("u1"); ok {
		t.Fatal("TTL 到期后不应命中")
	}
}

func TestOverwrite(t *testing.T) {
	c := New(60)
	c.Set("u1", sampleAuth("alice"))
	c.Set("u1", sampleAuth("bob"))

	got, ok := c.Get("u1")
	if !ok {
		t.Fatal("应命中")
	}
	if got.UserName != "bob" {
		t.Fatalf("覆盖后 UserName = %q, want bob", got.UserName)
	}
}

func TestDifferentUsersIsolated(t *testing.T) {
	c := New(60)
	c.Set("u1", sampleAuth("alice"))
	c.Set("u2", sampleAuth("bob"))

	a, _ := c.Get("u1")
	b, _ := c.Get("u2")
	if a.UserName != "alice" || b.UserName != "bob" {
		t.Fatalf("多用户缓存串号: u1=%q u2=%q", a.UserName, b.UserName)
	}
}

func TestZeroOrNegativeTTLDisablesCache(t *testing.T) {
	for _, ttl := range []int{0, -1, -60} {
		c := New(ttl)
		c.Set("u1", sampleAuth("alice"))
		if got, ok := c.Get("u1"); ok || got != nil {
			t.Fatalf("ttl=%d 时缓存应被完全禁用，但命中了 %+v", ttl, got)
		}
		c.Delete("u1")
		c.FlushAll()
	}
}
