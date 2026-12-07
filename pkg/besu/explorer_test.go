package besu

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDecodeIntegrityCalldataRoundTrip(t *testing.T) {
	ts := time.Date(2026, 12, 6, 10, 30, 0, 0, time.UTC)
	hash := strings.Repeat("ab", 32)
	commitInput, err := encodeCommitHash("shop:demo-shop-1", hash, ts, 3)
	if err != nil {
		t.Fatalf("encodeCommitHash failed: %v", err)
	}

	decoded := DecodeIntegrityCalldata(commitInput)
	if decoded == nil {
		t.Fatalf("expected decoded commitHash call, got nil")
	}
	if decoded.Method != "commitHash" {
		t.Fatalf("expected method commitHash, got %q", decoded.Method)
	}
	if decoded.RecordID != "shop:demo-shop-1" {
		t.Fatalf("expected recordId shop:demo-shop-1, got %q", decoded.RecordID)
	}
	if decoded.DataHash != hash {
		t.Fatalf("expected dataHash %q, got %q", hash, decoded.DataHash)
	}
	if decoded.Version != 3 {
		t.Fatalf("expected version 3, got %d", decoded.Version)
	}
	if decoded.Timestamp == nil || !decoded.Timestamp.Equal(ts) {
		t.Fatalf("expected timestamp %v, got %v", ts, decoded.Timestamp)
	}

	revokeInput := encodeMethod(revokeHashSig, encodeDynamicString("pledge-99"), encodeUint256(2))
	revoked := DecodeIntegrityCalldata(revokeInput)
	if revoked == nil {
		t.Fatalf("expected decoded revokeHash call, got nil")
	}
	if revoked.Method != "revokeHash" || revoked.RecordID != "pledge-99" || revoked.Version != 2 {
		t.Fatalf("unexpected revoke decode: %+v", revoked)
	}

	if got := DecodeIntegrityCalldata("0x12345678"); got != nil {
		t.Fatalf("expected nil for unknown selector, got %+v", got)
	}
}

func TestDecodeIntegrityLogHashCommitted(t *testing.T) {
	topic0 := "0x" + hex.EncodeToString(eventTopic(hashCommittedSig))
	recordTopic := "0x" + hex.EncodeToString(keccak256([]byte("pledge-1")))
	dataHash := strings.Repeat("cd", 32)
	ts := uint64(1796550000)
	data := "0x" + hex.EncodeToString(append(encodeUint256(ts), encodeUint256(4)...))

	entry := DecodeIntegrityLog("0x42699a7612a82f1d9c36148af9c77354759b210b", []string{topic0, recordTopic, "0x" + dataHash}, data, 0)
	if entry.Event != "HashCommitted" {
		t.Fatalf("expected HashCommitted, got %q", entry.Event)
	}
	if entry.DataHash != dataHash {
		t.Fatalf("expected dataHash %q, got %q", dataHash, entry.DataHash)
	}
	if entry.Version != 4 {
		t.Fatalf("expected version 4, got %d", entry.Version)
	}
	if entry.Timestamp == nil || entry.Timestamp.Unix() != int64(ts) {
		t.Fatalf("unexpected timestamp: %v", entry.Timestamp)
	}
}

func TestExplorerNodeInfoBlockAndTransaction(t *testing.T) {
	ts := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	hash := strings.Repeat("ef", 32)
	commitInput, err := encodeCommitHash("pledge-42", hash, ts, 1)
	if err != nil {
		t.Fatalf("encodeCommitHash failed: %v", err)
	}
	topic0 := "0x" + hex.EncodeToString(eventTopic(hashCommittedSig))
	logData := "0x" + hex.EncodeToString(append(encodeUint256(uint64(ts.Unix())), encodeUint256(1)...))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string            `json:"method"`
			Params []json.RawMessage `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "eth_blockNumber":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":"0x64"}`))
		case "eth_chainId":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":"0x539"}`))
		case "net_peerCount":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":"0x2"}`))
		case "web3_clientVersion":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":"besu/vngrocery-dev/v24.3.3"}`))
		case "eth_syncing":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":false}`))
		case "eth_call":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":"0x000000000000000000000000fe3b557e8fb62b89f4916b721be55ceb828dbd73"}`))
		case "eth_getBlockByNumber":
			resp := map[string]any{
				"jsonrpc": "2.0",
				"id":      1,
				"result": map[string]any{
					"number":           "0x64",
					"hash":             "0x" + strings.Repeat("11", 32),
					"parentHash":       "0x" + strings.Repeat("22", 32),
					"mixHash":          "0x63746963616c2062797a616e74696e65206661756c7420746f6c6572616e6365",
					"stateRoot":        "0x" + strings.Repeat("33", 32),
					"transactionsRoot": "0x" + strings.Repeat("44", 32),
					"receiptsRoot":     "0x" + strings.Repeat("55", 32),
					"miner":            "0x0eb968de631abc65322ecdca5dfdf9c6296e52f4",
					"timestamp":        "0x6b15e213",
					"gasUsed":          "0x15f90",
					"gasLimit":         "0x1c9c380",
					"size":             "0x282",
					"extraData":        "0x00",
					"transactions": []map[string]any{
						{
							"hash":             "0x" + strings.Repeat("99", 32),
							"from":             "0xfe3b557e8fb62b89f4916b721be55ceb828dbd73",
							"to":               "0x42699a7612a82f1d9c36148af9c77354759b210b",
							"nonce":            "0x7",
							"gas":              "0x3d090",
							"gasPrice":         "0x0",
							"transactionIndex": "0x0",
							"input":            commitInput,
						},
					},
				},
			}
			_ = json.NewEncoder(w).Encode(resp)
		case "eth_getTransactionByHash":
			resp := map[string]any{
				"jsonrpc": "2.0",
				"id":      1,
				"result": map[string]any{
					"hash":             "0x" + strings.Repeat("99", 32),
					"blockHash":        "0x" + strings.Repeat("11", 32),
					"blockNumber":      "0x64",
					"transactionIndex": "0x0",
					"from":             "0xfe3b557e8fb62b89f4916b721be55ceb828dbd73",
					"to":               "0x42699a7612a82f1d9c36148af9c77354759b210b",
					"nonce":            "0x7",
					"gas":              "0x3d090",
					"gasPrice":         "0x0",
					"value":            "0x0",
					"input":            commitInput,
				},
			}
			_ = json.NewEncoder(w).Encode(resp)
		case "eth_getTransactionReceipt":
			resp := map[string]any{
				"jsonrpc": "2.0",
				"id":      1,
				"result": map[string]any{
					"transactionHash":   "0x" + strings.Repeat("99", 32),
					"blockHash":         "0x" + strings.Repeat("11", 32),
					"blockNumber":       "0x64",
					"transactionIndex":  "0x0",
					"gasUsed":           "0x15f90",
					"cumulativeGasUsed": "0x15f90",
					"status":            "0x1",
					"logs": []map[string]any{
						{
							"address":  "0x42699a7612a82f1d9c36148af9c77354759b210b",
							"topics":   []string{topic0, "0x" + strings.Repeat("01", 32), "0x" + hash},
							"data":     logData,
							"logIndex": "0x0",
						},
					},
				},
			}
			_ = json.NewEncoder(w).Encode(resp)
		default:
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":null}`))
		}
	}))
	defer srv.Close()

	client := NewClient(Config{
		RPCURL:          srv.URL,
		ContractAddress: "0x42699a7612a82f1d9c36148af9c77354759b210b",
		FromAddress:     "0xfe3b557e8fb62b89f4916b721be55ceb828dbd73",
	})

	info, err := client.NodeInfo(context.Background())
	if err != nil {
		t.Fatalf("NodeInfo failed: %v", err)
	}
	if !info.Reachable || info.BlockNumber != 100 || info.ChainID != 1337 || info.Consensus != "QBFT" {
		t.Fatalf("unexpected NodeInfo: %+v", info)
	}
	if !strings.EqualFold(info.ContractOwner, "0xfe3b557e8fb62b89f4916b721be55ceb828dbd73") {
		t.Fatalf("expected contract owner decoded, got %q", info.ContractOwner)
	}

	blk, err := client.GetBlockByNumber(context.Background(), 100, true)
	if err != nil || blk == nil {
		t.Fatalf("GetBlockByNumber failed: %v", err)
	}
	if blk.TxCount != 1 || blk.Transactions[0].Method != "commitHash" {
		t.Fatalf("unexpected block txs: %+v", blk.Transactions)
	}

	tx, err := client.GetTransaction(context.Background(), "0x"+strings.Repeat("99", 32))
	if err != nil || tx == nil {
		t.Fatalf("GetTransaction failed: %v", err)
	}
	if tx.Status != "success" || tx.GasUsed != 90000 || tx.Decoded == nil || tx.Decoded.RecordID != "pledge-42" {
		t.Fatalf("unexpected tx detail: %+v", tx)
	}
	if len(tx.Logs) != 1 || tx.Logs[0].Event != "HashCommitted" || tx.Logs[0].Version != 1 {
		t.Fatalf("unexpected decoded logs: %+v", tx.Logs)
	}
}
