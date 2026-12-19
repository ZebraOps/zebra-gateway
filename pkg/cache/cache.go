package cache

import (
	"fmt"
	"time"

	gocache "github.com/patrickmn/go-cache"

	"github.com/ZebraOps/zebra-gateway/internal/types"
)

// AuthCache 用户权限缓存，基于 patrickmn/go-cache 实现内存缓存 + TTL
type AuthCache struct {
	c   *gocache.Cache
	ttl time.Duration
}

// New 创建权限缓存实例，ttlSeconds 为缓存有效期（秒）；ttlSeconds <= 0 表示禁用缓存
func New(ttlSeconds int) *AuthCache {
	if ttlSeconds <= 0 {
		return &AuthCache{ttl: 0}
	}
	ttl := time.Duration(ttlSeconds) * time.Second
	// 清理间隔设为 TTL 的 2 倍，避免频繁 GC
	return &AuthCache{
		c:   gocache.New(ttl, ttl*2),
		ttl: ttl,
	}
}

// Set 将用户权限数据写入缓存
func (a *AuthCache) Set(userID string, data *types.RBACAuthData) {
	if a == nil || a.ttl <= 0 || a.c == nil {
		return
	}
	a.c.Set(cacheKey(userID), data, a.ttl)
}

// Get 从缓存读取用户权限数据，第二个返回值表示是否命中
func (a *AuthCache) Get(userID string) (*types.RBACAuthData, bool) {
	if a == nil || a.ttl <= 0 || a.c == nil {
		return nil, false
	}
	val, ok := a.c.Get(cacheKey(userID))
	if !ok {
		return nil, false
	}
	data, ok := val.(*types.RBACAuthData)
	return data, ok
}

// FlushAll 清空全部用户权限缓存。
//
// 为什么不做「按用户精确失效」：RBAC 改一个角色的功能点时，影响的是「所有持有该角色的用户」，
// 让 RBAC 侧反查用户列表既不实时也容易漏（用户还可能通过岗位/组织间接获得角色）。
// 权限缓存的条目数等于「活跃用户数」，全清一次代价可以忽略，而漏清的代价是「改了权限不生效」。
func (a *AuthCache) FlushAll() {
	if a == nil || a.c == nil {
		return
	}
	a.c.Flush()
}

// Delete 主动删除用户权限缓存（如用户角色变更时调用）
func (a *AuthCache) Delete(userID string) {
	if a == nil || a.c == nil {
		return
	}
	a.c.Delete(cacheKey(userID))
}

func cacheKey(userID string) string {
	return fmt.Sprintf("auth:%s", userID)
}
