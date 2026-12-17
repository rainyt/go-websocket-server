package util

import (
	"sync"

	jsoniter "github.com/json-iterator/go"
)

type Map struct {
	lock  sync.RWMutex
	size  int
	sizes map[string]int
	Data  map[string]any
}

// Copy 返回 Data 的浅拷贝（遍历复制，比 JSON 往返高效）
// 注意：所有调用方仅用于序列化下发给客户端或本地只读访问，浅拷贝满足需求
func (m *Map) Copy() map[string]any {
	m.lock.RLock()
	defer m.lock.RUnlock()
	result := make(map[string]any, len(m.Data))
	for k, v := range m.Data {
		result[k] = v
	}
	return result
}

func CreateMap() *Map {
	return &Map{
		Data: map[string]any{},
	}
}

func (m *Map) Store(key string, data any) {
	m.lock.Lock()
	m.Data[key] = data
	m.sizes = nil
	m.size = 0
	m.lock.Unlock()
}

func (m *Map) GetData(key string, data any) any {
	m.lock.RLock()
	defer m.lock.RUnlock()
	return m.Data[key]
}

func GetMapValueToInt(data any, key string) int {
	pMap, pBool := data.(map[string]any)
	if pBool {
		v, b := pMap[key]
		if b {
			v2, b2 := v.(float64)
			if b2 {
				return int(v2)
			}
			return 0
		}
		return 0
	} else {
		return 0
	}
}

func GetMapValueToAny(data any, key string) any {
	pMap, pBool := data.(map[string]any)
	if pBool {
		v, b := pMap[key]
		if b {
			return v
		}
		return nil
	} else {
		return nil
	}
}

func GetMapValueToString(data any, key string) string {
	pMap, pBool := data.(map[string]any)
	if pBool {
		v, b := pMap[key]
		if b {
			v2, b2 := v.(string)
			if b2 {
				return v2
			}
			return ""
		}
		return ""
	} else {
		return ""
	}
}

func SetJsonTo(data any, to any) bool {
	j, b := jsoniter.ConfigCompatibleWithStandardLibrary.Marshal(data)
	if b == nil {
		e := jsoniter.ConfigCompatibleWithStandardLibrary.Unmarshal(j, &to)
		if e == nil {
			return true
		} else {
			return false
		}
	}
	return false
}

// MergeLimited 按编码后的字节数和键数限制增量更新，超限时整批拒绝。
// 值来自已解析的消息，写入后按只读数据使用。
func (m *Map) MergeLimited(patch map[string]any, maxKeys, maxBytes int) bool {
	m.lock.Lock()
	defer m.lock.Unlock()
	if len(patch) > maxKeys {
		return false
	}
	if m.sizes == nil && len(m.Data) > 0 {
		var existing map[string]int = make(map[string]int, len(m.Data))
		var total int
		for k, v := range m.Data {
			raw, err := jsoniter.ConfigCompatibleWithStandardLibrary.Marshal(map[string]any{k: v})
			if err != nil {
				return false
			}
			existing[k] = len(raw)
			total += len(raw)
		}
		m.size, m.sizes = total, existing
	}
	var nextSize int = m.size
	var count int = len(m.Data)
	var sizes map[string]int = make(map[string]int, len(patch))
	for key, value := range patch {
		if _, exists := m.Data[key]; !exists {
			count++
		}
		if count > maxKeys {
			return false
		}
		raw, err := jsoniter.ConfigCompatibleWithStandardLibrary.Marshal(value)
		if err != nil {
			return false
		}
		encodedKey, err := jsoniter.ConfigCompatibleWithStandardLibrary.Marshal(key)
		if err != nil {
			return false
		}
		sizes[key] = len(encodedKey) + len(raw) + 2
		nextSize += sizes[key] - m.sizes[key]
	}
	if nextSize+2 > maxBytes {
		return false
	}
	if m.sizes == nil {
		m.sizes = make(map[string]int)
	}
	for key, value := range patch {
		m.Data[key] = value
		m.sizes[key] = sizes[key]
	}
	m.size = nextSize
	return true
}
