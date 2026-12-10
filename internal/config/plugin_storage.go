package config

import (
	"encoding/json"

	"onon/internal/session"

	lua "github.com/yuin/gopher-lua"
)

const PluginStorageValueLimit = 64 << 10
const pluginStorageValueLimit = PluginStorageValueLimit

func newLuaPluginStorage(L *lua.LState, pluginID string) *lua.LTable {
	storage := L.NewTable()
	L.SetField(storage, "get", L.NewFunction(func(L *lua.LState) int {
		key := L.CheckString(2)
		data, ok, err := getPluginStorageValue(pluginID, key)
		if err != nil {
			L.RaiseError("plugin storage get: %v", err)
		}
		if !ok {
			L.Push(lua.LNil)
			return 1
		}
		value, err := decodePluginStorageValue(L, data)
		if err != nil {
			L.RaiseError("plugin storage get: %v", err)
		}
		L.Push(value)
		return 1
	}))
	L.SetField(storage, "set", L.NewFunction(func(L *lua.LState) int {
		key := L.CheckString(2)
		data, err := encodePluginStorageValue(L.Get(3))
		if err != nil {
			L.RaiseError("plugin storage set: %v", err)
		}
		if len(data) > pluginStorageValueLimit {
			L.RaiseError("plugin storage set: value exceeds %d byte limit", pluginStorageValueLimit)
		}
		if err := setPluginStorageValue(pluginID, key, data); err != nil {
			L.RaiseError("plugin storage set: %v", err)
		}
		return 0
	}))
	L.SetField(storage, "delete", L.NewFunction(func(L *lua.LState) int {
		if err := deletePluginStorageValue(pluginID, L.CheckString(2)); err != nil {
			L.RaiseError("plugin storage delete: %v", err)
		}
		return 0
	}))
	L.SetField(storage, "keys", L.NewFunction(func(L *lua.LState) int {
		keys, err := pluginStorageKeys(pluginID)
		if err != nil {
			L.RaiseError("plugin storage keys: %v", err)
		}
		result := L.NewTable()
		for i, key := range keys {
			result.RawSetInt(i+1, lua.LString(key))
		}
		L.Push(result)
		return 1
	}))
	return storage
}

func getPluginStorageValue(pluginID, key string) ([]byte, bool, error) {
	return session.Default.GetPluginValue(pluginID, key)
}

func setPluginStorageValue(pluginID, key string, data []byte) error {
	return session.Default.SetPluginValue(pluginID, key, data)
}

func deletePluginStorageValue(pluginID, key string) error {
	return session.Default.DeletePluginValue(pluginID, key)
}

func pluginStorageKeys(pluginID string) ([]string, error) {
	return session.Default.PluginKeys(pluginID)
}

func encodePluginStorageValue(value lua.LValue) ([]byte, error) {
	converted, err := luaJSONValue(value, nil, nil, make(map[*lua.LTable]bool), "value", true)
	if err != nil {
		return nil, err
	}
	return json.Marshal(converted)
}

func decodePluginStorageValue(L *lua.LState, data []byte) (lua.LValue, error) {
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return nil, err
	}
	return jsonLuaValue(L, value, nil, nil)
}
