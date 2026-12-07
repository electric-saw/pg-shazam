package raft

import (
	"bytes"
	"encoding/json"
	"io"
	"testing"

	"github.com/hashicorp/raft"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func applyCommand(t *testing.T, f *ProxyFSM, cmdType string, data interface{}) interface{} {
	t.Helper()
	dataBytes, err := json.Marshal(map[string]interface{}{"type": cmdType, "data": data})
	require.NoError(t, err)
	return f.Apply(&raft.Log{Data: dataBytes})
}

func TestFSMSetKV(t *testing.T) {
	f := NewProxyFSM(nil)

	var hookedKey string
	var hookedValue []byte
	hookCalled := false
	f.SetKVHook(func(key string, value []byte) {
		hookCalled = true
		hookedKey, hookedValue = key, value
	})

	require.Nil(t, applyCommand(t, f, CommandSetKV, map[string]interface{}{
		"key":   "hashset:db:table",
		"value": []byte("encoded"),
	}))

	assert.True(t, hookCalled)
	assert.Equal(t, "hashset:db:table", hookedKey)
	assert.Equal(t, []byte("encoded"), hookedValue)

	v, ok := f.GetKV("hashset:db:table")
	require.True(t, ok)
	assert.Equal(t, []byte("encoded"), v)
}

func TestFSMDeleteKV(t *testing.T) {
	f := NewProxyFSM(nil)
	f.SetKVHook(func(key string, value []byte) {})
	require.Nil(t, applyCommand(t, f, CommandSetKV, map[string]interface{}{
		"key": "k", "value": []byte("v"),
	}))

	require.Nil(t, applyCommand(t, f, CommandDeleteKV, map[string]string{"key": "k"}))

	_, ok := f.GetKV("k")
	assert.False(t, ok)
}

func TestFSMKVSnapshotRestore(t *testing.T) {
	f := NewProxyFSM(nil)
	require.Nil(t, applyCommand(t, f, CommandSetKV, map[string]interface{}{
		"key": "k", "value": []byte("v"),
	}))

	snap, err := f.Snapshot()
	require.NoError(t, err)
	data, err := json.Marshal(snap.(*ProxyFSMSnapshot))
	require.NoError(t, err)

	f2 := NewProxyFSM(nil)
	require.NoError(t, f2.Restore(io.NopCloser(bytes.NewReader(data))))

	v, ok := f2.GetKV("k")
	require.True(t, ok)
	assert.Equal(t, []byte("v"), v)
}