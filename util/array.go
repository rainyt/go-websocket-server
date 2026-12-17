package util

import "sync"

type Array struct {
	lock sync.RWMutex
	List []any `json:"list"`
}

func CreateArray() *Array {
	return &Array{
		List: []any{},
	}
}

// 添加数组
func (a *Array) Push(o any) {
	a.lock.Lock()
	a.List = append(a.List, o)
	a.lock.Unlock()
}

// 从数组中删除
func (a *Array) Remove(o any) bool {
	a.lock.Lock()
	defer a.lock.Unlock()
	for i := 0; i < len(a.List); i++ {
		if a.List[i] == o {
			copy(a.List[i:], a.List[i+1:])
			a.List[len(a.List)-1] = nil
			a.List = a.List[:len(a.List)-1]
			return true
		}
	}
	return false
}

// 获取数组长度
func (a *Array) Length() int {
	a.lock.RLock()
	defer a.lock.RUnlock()
	return len(a.List)
}

// 获取位置，如果不存在则会返回-1
func (a *Array) IndexOf(o any) int {
	a.lock.RLock()
	defer a.lock.RUnlock()
	for i := 0; i < len(a.List); i++ {
		if a.List[i] == o {
			return i
		}
	}
	return -1
}

// Snapshot 返回独立切片，便于在容器锁外广播。
func (a *Array) Snapshot() []any {
	a.lock.RLock()
	defer a.lock.RUnlock()
	return append([]any{}, a.List...)
}
