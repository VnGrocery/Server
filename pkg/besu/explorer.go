package besu

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/sha3"
)

const (
	commitHashSig    = "commitHash(string,bytes32,uint256,uint256)"
	revokeHashSig    = "revokeHash(string,uint256)"
	hashCommittedSig = "HashCommitted(string,bytes32,uint256,uint256)"
	hashRevokedSig   = "HashRevoked(string,uint256)"
	ownerMethodSig   = "owner()"
)

// NodeInfo summarizes the live status of the connected Hyperledger Besu node
// and the deployed IntegrityRegistry smart contract.
type NodeInfo struct {
	Reachable       bool   `json:"reachable"`
	ClientVersion   string `json:"clientVersion"`
	ChainID         int64  `json:"chainId"`
	BlockNumber     int64  `json:"blockNumber"`
	PeerCount       int    `json:"peerCount"`
	Syncing         bool   `json:"syncing"`
	Consensus       string `json:"consensus"`
	ContractAddress string `json:"contractAddress"`
	ContractOwner   string `json:"contractOwner,omitempty"`
	SignerAddress   string `json:"signerAddress,omitempty"`
	RPCURLCount     int    `json:"rpcUrlCount"`
	Error           string `json:"error,omitempty"`
}

// DecodedContractCall is the ABI-decoded IntegrityRegistry call extracted from
// raw transaction calldata.
type DecodedContractCall struct {
	Method    string     `json:"method"`
	Signature string     `json:"signature"`
	RecordID  string     `json:"recordId"`
	DataHash  string     `json:"dataHash,omitempty"`
	Timestamp *time.Time `json:"timestamp,omitempty"`
	Version   int        `json:"version,omitempty"`
}

// EventLog represents a transaction receipt log, enriched with decoded fields
// when emitted by IntegrityRegistry.
type EventLog struct {
	LogIndex     int        `json:"logIndex"`
	Address      string     `json:"address"`
	Event        string     `json:"event,omitempty"`
	Topics       []string   `json:"topics"`
	Data         string     `json:"data"`
	RecordIDHash string     `json:"recordIdHash,omitempty"`
	DataHash     string     `json:"dataHash,omitempty"`
	Timestamp    *time.Time `json:"timestamp,omitempty"`
	Version      int        `json:"version,omitempty"`
}

// TxSummary is a compact representation of a transaction inside a block.
type TxSummary struct {
	Hash             string               `json:"hash"`
	From             string               `json:"from"`
	To               string               `json:"to"`
	Nonce            uint64               `json:"nonce"`
	Gas              uint64               `json:"gas"`
	GasPrice         string               `json:"gasPrice"`
	TransactionIndex int                  `json:"transactionIndex"`
	InputSize        int                  `json:"inputSize"`
	Method           string               `json:"method,omitempty"`
	Decoded          *DecodedContractCall `json:"decoded,omitempty"`
}

// BlockDetail contains header metadata and transactions for a Besu block.
type BlockDetail struct {
	Number           int64       `json:"number"`
	Hash             string      `json:"hash"`
	ParentHash       string      `json:"parentHash"`
	StateRoot        string      `json:"stateRoot"`
	TransactionsRoot string      `json:"transactionsRoot"`
	ReceiptsRoot     string      `json:"receiptsRoot"`
	Miner            string      `json:"miner"`
	Timestamp        *time.Time  `json:"timestamp,omitempty"`
	GasUsed          uint64      `json:"gasUsed"`
	GasLimit         uint64      `json:"gasLimit"`
	Size             uint64      `json:"size"`
	ExtraData        string      `json:"extraData"`
	TxCount          int         `json:"txCount"`
	Transactions     []TxSummary `json:"transactions"`
}

// TransactionDetail combines eth_getTransactionByHash, eth_getTransactionReceipt,
// block timestamp, decoded calldata, and decoded event logs.
type TransactionDetail struct {
	Hash              string               `json:"hash"`
	BlockNumber       int64                `json:"blockNumber"`
	BlockHash         string               `json:"blockHash"`
	Timestamp         *time.Time           `json:"timestamp,omitempty"`
	TransactionIndex  int                  `json:"transactionIndex"`
	From              string               `json:"from"`
	To                string               `json:"to"`
	Nonce             uint64               `json:"nonce"`
	Gas               uint64               `json:"gas"`
	GasUsed           uint64               `json:"gasUsed"`
	CumulativeGasUsed uint64               `json:"cumulativeGasUsed"`
	GasPrice          string               `json:"gasPrice"`
	Value             string               `json:"value"`
	Status            string               `json:"status"`
	Input             string               `json:"input"`
	LogsCount         int                  `json:"logsCount"`
	Logs              []EventLog           `json:"logs"`
	Decoded           *DecodedContractCall `json:"decoded,omitempty"`
}

func methodRequiresContract(method string) bool {
	switch method {
	case "eth_call", "eth_sendTransaction", "eth_sendRawTransaction":
		return true
	default:
		return false
	}
}

func (c *Client) ContractAddress() string {
	if c == nil {
		return ""
	}
	return c.contractAddress
}

func (c *Client) FromAddress() string {
	if c == nil {
		return ""
	}
	return c.fromAddress
}

func (c *Client) RPCURLs() []string {
	if c == nil {
		return nil
	}
	out := make([]string, len(c.rpcURLs))
	copy(out, c.rpcURLs)
	return out
}

type rawRPCBlock struct {
	Number           string            `json:"number"`
	Hash             string            `json:"hash"`
	ParentHash       string            `json:"parentHash"`
	MixHash          string            `json:"mixHash"`
	StateRoot        string            `json:"stateRoot"`
	TransactionsRoot string            `json:"transactionsRoot"`
	ReceiptsRoot     string            `json:"receiptsRoot"`
	Miner            string            `json:"miner"`
	Timestamp        string            `json:"timestamp"`
	GasUsed          string            `json:"gasUsed"`
	GasLimit         string            `json:"gasLimit"`
	Size             string            `json:"size"`
	ExtraData        string            `json:"extraData"`
	Transactions     []json.RawMessage `json:"transactions"`
}

type rawRPCTransaction struct {
	Hash             string `json:"hash"`
	BlockHash        string `json:"blockHash"`
	BlockNumber      string `json:"blockNumber"`
	TransactionIndex string `json:"transactionIndex"`
	From             string `json:"from"`
	To               string `json:"to"`
	Nonce            string `json:"nonce"`
	Gas              string `json:"gas"`
	GasPrice         string `json:"gasPrice"`
	Value            string `json:"value"`
	Input            string `json:"input"`
}

type rawRPCLog struct {
	Address  string   `json:"address"`
	Topics   []string `json:"topics"`
	Data     string   `json:"data"`
	LogIndex string   `json:"logIndex"`
}

type rawRPCReceipt struct {
	TransactionHash   string      `json:"transactionHash"`
	BlockHash         string      `json:"blockHash"`
	BlockNumber       string      `json:"blockNumber"`
	TransactionIndex  string      `json:"transactionIndex"`
	From              string      `json:"from"`
	To                string      `json:"to"`
	GasUsed           string      `json:"gasUsed"`
	CumulativeGasUsed string      `json:"cumulativeGasUsed"`
	Status            string      `json:"status"`
	Logs              []rawRPCLog `json:"logs"`
}

// NodeInfo queries live metadata from the Besu node and IntegrityRegistry contract.
func (c *Client) NodeInfo(ctx context.Context) (NodeInfo, error) {
	info := NodeInfo{
		ContractAddress: c.contractAddress,
		SignerAddress:   c.fromAddress,
		RPCURLCount:     len(c.rpcURLs),
		Consensus:       "QBFT",
	}
	if c == nil || len(c.rpcURLs) == 0 {
		info.Error = "Besu RPC client is not configured"
		return info, fmt.Errorf("%s", info.Error)
	}

	var blockHex string
	if err := c.rpc(ctx, "eth_blockNumber", []any{}, &blockHex); err != nil {
		info.Error = err.Error()
		return info, err
	}
	info.Reachable = true
	if num, err := parseHexInt64(blockHex); err == nil {
		info.BlockNumber = num
	}

	var chainHex string
	if err := c.rpc(ctx, "eth_chainId", []any{}, &chainHex); err == nil {
		if id, err := parseHexInt64(chainHex); err == nil {
			info.ChainID = id
		}
	}

	var peerHex string
	if err := c.rpc(ctx, "net_peerCount", []any{}, &peerHex); err == nil {
		if peers, err := parseHexInt64(peerHex); err == nil {
			info.PeerCount = int(peers)
		}
	}

	var version string
	if err := c.rpc(ctx, "web3_clientVersion", []any{}, &version); err == nil {
		info.ClientVersion = strings.TrimSpace(version)
	}

	var syncingRaw json.RawMessage
	if err := c.rpc(ctx, "eth_syncing", []any{}, &syncingRaw); err == nil {
		trimmed := strings.TrimSpace(string(syncingRaw))
		info.Syncing = trimmed != "" && trimmed != "false" && trimmed != "null"
	}

	var latest rawRPCBlock
	if err := c.rpc(ctx, "eth_getBlockByNumber", []any{"latest", false}, &latest); err == nil {
		if detected := detectConsensus(latest.MixHash); detected != "" {
			info.Consensus = detected
		}
	}

	if c.contractAddress != "" {
		ownerSelector := "0x" + hex.EncodeToString(methodSelector(ownerMethodSig))
		var ownerOut string
		if err := c.rpc(ctx, "eth_call", []any{
			map[string]string{
				"to":   c.contractAddress,
				"data": ownerSelector,
			},
			"latest",
		}, &ownerOut); err == nil {
			if addr := decodeAddressWord(ownerOut); addr != "" {
				info.ContractOwner = addr
			}
		}
	}

	return info, nil
}

// GetBlockByNumber fetches a single block by number (or "latest" when number < 0).
func (c *Client) GetBlockByNumber(ctx context.Context, number int64, fullTx bool) (*BlockDetail, error) {
	tag := "latest"
	if number >= 0 {
		tag = hexUint64(uint64(number))
	}
	var raw *rawRPCBlock
	if err := c.rpc(ctx, "eth_getBlockByNumber", []any{tag, fullTx}, &raw); err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, nil
	}
	return parseRawBlock(raw), nil
}

// GetBlockByHash fetches a single block by its 32-byte hash.
func (c *Client) GetBlockByHash(ctx context.Context, hash string, fullTx bool) (*BlockDetail, error) {
	var raw *rawRPCBlock
	if err := c.rpc(ctx, "eth_getBlockByHash", []any{strings.TrimSpace(hash), fullTx}, &raw); err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, nil
	}
	return parseRawBlock(raw), nil
}

// GetLatestBlocks returns up to count most recent blocks, newest first.
func (c *Client) GetLatestBlocks(ctx context.Context, count int) ([]BlockDetail, error) {
	if count <= 0 {
		count = 10
	}
	if count > 50 {
		count = 50
	}
	latest, err := c.GetBlockByNumber(ctx, -1, true)
	if err != nil {
		return nil, err
	}
	if latest == nil {
		return nil, nil
	}
	blocks := make([]BlockDetail, 0, count)
	blocks = append(blocks, *latest)
	for i := int64(1); i < int64(count) && latest.Number-i >= 0; i++ {
		blk, err := c.GetBlockByNumber(ctx, latest.Number-i, true)
		if err != nil {
			break
		}
		if blk != nil {
			blocks = append(blocks, *blk)
		}
	}
	return blocks, nil
}

// GetTransaction fetches full transaction details, receipt, block timestamp,
// decoded IntegrityRegistry calldata, and decoded event logs.
func (c *Client) GetTransaction(ctx context.Context, txHash string) (*TransactionDetail, error) {
	hash := strings.TrimSpace(txHash)
	var rawTx *rawRPCTransaction
	if err := c.rpc(ctx, "eth_getTransactionByHash", []any{hash}, &rawTx); err != nil {
		return nil, err
	}
	if rawTx == nil {
		return nil, nil
	}

	detail := &TransactionDetail{
		Hash:     rawTx.Hash,
		BlockHash: rawTx.BlockHash,
		From:     rawTx.From,
		To:       rawTx.To,
		Nonce:    parseHexUint64OrZero(rawTx.Nonce),
		Gas:      parseHexUint64OrZero(rawTx.Gas),
		GasPrice: parseHexBigIntDecimal(rawTx.GasPrice),
		Value:    parseHexBigIntDecimal(rawTx.Value),
		Status:   "pending",
		Input:    rawTx.Input,
		Logs:     []EventLog{},
		Decoded:  DecodeIntegrityCalldata(rawTx.Input),
	}
	if rawTx.BlockNumber != "" {
		if num, err := parseHexInt64(rawTx.BlockNumber); err == nil {
			detail.BlockNumber = num
		}
	}
	if rawTx.TransactionIndex != "" {
		if idx, err := parseHexInt64(rawTx.TransactionIndex); err == nil {
			detail.TransactionIndex = int(idx)
		}
	}

	var receipt *rawRPCReceipt
	if err := c.rpc(ctx, "eth_getTransactionReceipt", []any{hash}, &receipt); err == nil && receipt != nil {
		detail.GasUsed = parseHexUint64OrZero(receipt.GasUsed)
		detail.CumulativeGasUsed = parseHexUint64OrZero(receipt.CumulativeGasUsed)
		if receipt.BlockNumber != "" {
			if num, err := parseHexInt64(receipt.BlockNumber); err == nil {
				detail.BlockNumber = num
			}
		}
		if receipt.BlockHash != "" {
			detail.BlockHash = receipt.BlockHash
		}
		if receipt.Status != "" {
			if st, err := parseHexInt64(receipt.Status); err == nil {
				if st == 1 {
					detail.Status = "success"
				} else {
					detail.Status = "reverted"
				}
			}
		} else if detail.BlockNumber > 0 {
			detail.Status = "success"
		}

		detail.LogsCount = len(receipt.Logs)
		detail.Logs = make([]EventLog, 0, len(receipt.Logs))
		for i, rawLog := range receipt.Logs {
			idx := i
			if rawLog.LogIndex != "" {
				if parsed, err := parseHexInt64(rawLog.LogIndex); err == nil {
					idx = int(parsed)
				}
			}
			detail.Logs = append(detail.Logs, DecodeIntegrityLog(rawLog.Address, rawLog.Topics, rawLog.Data, idx))
		}
	}

	if detail.BlockNumber > 0 {
		if ts, err := c.getBlockTime(ctx, detail.BlockNumber); err == nil {
			detail.Timestamp = ts
		}
	}

	return detail, nil
}

// DecodeIntegrityCalldata decodes IntegrityRegistry commitHash or revokeHash
// calldata directly from raw hex transaction input.
func DecodeIntegrityCalldata(input string) *DecodedContractCall {
	trimmed := strings.TrimPrefix(strings.TrimSpace(input), "0x")
	if len(trimmed) < 8 || len(trimmed)%2 != 0 {
		return nil
	}
	raw, err := hex.DecodeString(trimmed)
	if err != nil || len(raw) < 4 {
		return nil
	}
	selector := raw[:4]
	params := raw[4:]

	switch {
	case bytes.Equal(selector, methodSelector(commitHashSig)):
		if len(params) < 4*32 {
			return nil
		}
		strOffset, err := parseWordUint(params[0:32])
		if err != nil {
			return nil
		}
		recordID, ok := decodeDynamicStringAt(params, strOffset)
		if !ok {
			return nil
		}
		dataHash := hex.EncodeToString(params[32:64])
		tsVal, err := parseWordUint(params[64:96])
		if err != nil {
			return nil
		}
		verVal, err := parseWordUint(params[96:128])
		if err != nil {
			return nil
		}
		decoded := &DecodedContractCall{
			Method:    "commitHash",
			Signature: commitHashSig,
			RecordID:  recordID,
			DataHash:  dataHash,
			Version:   int(verVal),
		}
		if tsVal > 0 {
			ts := time.Unix(int64(tsVal), 0).UTC()
			decoded.Timestamp = &ts
		}
		return decoded

	case bytes.Equal(selector, methodSelector(revokeHashSig)):
		if len(params) < 2*32 {
			return nil
		}
		strOffset, err := parseWordUint(params[0:32])
		if err != nil {
			return nil
		}
		recordID, ok := decodeDynamicStringAt(params, strOffset)
		if !ok {
			return nil
		}
		verVal, err := parseWordUint(params[32:64])
		if err != nil {
			return nil
		}
		return &DecodedContractCall{
			Method:    "revokeHash",
			Signature: revokeHashSig,
			RecordID:  recordID,
			Version:   int(verVal),
		}
	default:
		return nil
	}
}

// DecodeIntegrityLog enriches a receipt log if topic[0] matches an
// IntegrityRegistry event signature.
func DecodeIntegrityLog(address string, topics []string, data string, logIndex int) EventLog {
	entry := EventLog{
		LogIndex: logIndex,
		Address:  address,
		Topics:   topics,
		Data:     data,
	}
	if len(topics) == 0 {
		return entry
	}
	topic0 := strings.ToLower(strings.TrimSpace(topics[0]))
	committedTopic := "0x" + hex.EncodeToString(eventTopic(hashCommittedSig))
	revokedTopic := "0x" + hex.EncodeToString(eventTopic(hashRevokedSig))

	switch topic0 {
	case committedTopic:
		entry.Event = "HashCommitted"
		if len(topics) > 1 {
			entry.RecordIDHash = topics[1]
		}
		if len(topics) > 2 {
			entry.DataHash = strings.TrimPrefix(strings.ToLower(topics[2]), "0x")
		}
		if words, err := decodeWords(data); err == nil && len(words) >= 2 {
			if tsVal, err := parseWordUint(words[0]); err == nil && tsVal > 0 {
				ts := time.Unix(int64(tsVal), 0).UTC()
				entry.Timestamp = &ts
			}
			if verVal, err := parseWordUint(words[1]); err == nil {
				entry.Version = int(verVal)
			}
		}
	case revokedTopic:
		entry.Event = "HashRevoked"
		if len(topics) > 1 {
			entry.RecordIDHash = topics[1]
		}
		if words, err := decodeWords(data); err == nil && len(words) >= 1 {
			if verVal, err := parseWordUint(words[0]); err == nil {
				entry.Version = int(verVal)
			}
		}
	}
	return entry
}

func eventTopic(signature string) []byte {
	return keccak256([]byte(signature))
}

func keccak256(data []byte) []byte {
	hasher := sha3.NewLegacyKeccak256()
	_, _ = hasher.Write(data)
	return hasher.Sum(nil)
}

func parseRawBlock(raw *rawRPCBlock) *BlockDetail {
	block := &BlockDetail{
		Number:           parseHexInt64OrZero(raw.Number),
		Hash:             raw.Hash,
		ParentHash:       raw.ParentHash,
		StateRoot:        raw.StateRoot,
		TransactionsRoot: raw.TransactionsRoot,
		ReceiptsRoot:     raw.ReceiptsRoot,
		Miner:            raw.Miner,
		GasUsed:          parseHexUint64OrZero(raw.GasUsed),
		GasLimit:         parseHexUint64OrZero(raw.GasLimit),
		Size:             parseHexUint64OrZero(raw.Size),
		ExtraData:        raw.ExtraData,
		TxCount:          len(raw.Transactions),
		Transactions:     make([]TxSummary, 0, len(raw.Transactions)),
	}
	if tsVal, err := parseHexInt64(raw.Timestamp); err == nil && tsVal > 0 {
		ts := time.Unix(tsVal, 0).UTC()
		block.Timestamp = &ts
	}

	for _, rawTx := range raw.Transactions {
		trimmed := bytes.TrimSpace(rawTx)
		if len(trimmed) == 0 {
			continue
		}
		if trimmed[0] == '"' {
			var txHash string
			if err := json.Unmarshal(trimmed, &txHash); err == nil {
				block.Transactions = append(block.Transactions, TxSummary{Hash: txHash})
			}
			continue
		}
		var tx rawRPCTransaction
		if err := json.Unmarshal(trimmed, &tx); err != nil {
			continue
		}
		decoded := DecodeIntegrityCalldata(tx.Input)
		method := ""
		if decoded != nil {
			method = decoded.Method
		} else if len(strings.TrimPrefix(tx.Input, "0x")) >= 8 {
			method = "0x" + strings.TrimPrefix(tx.Input, "0x")[:8]
		}
		inputBytes := len(strings.TrimPrefix(tx.Input, "0x")) / 2
		block.Transactions = append(block.Transactions, TxSummary{
			Hash:             tx.Hash,
			From:             tx.From,
			To:               tx.To,
			Nonce:            parseHexUint64OrZero(tx.Nonce),
			Gas:              parseHexUint64OrZero(tx.Gas),
			GasPrice:         parseHexBigIntDecimal(tx.GasPrice),
			TransactionIndex: int(parseHexInt64OrZero(tx.TransactionIndex)),
			InputSize:        inputBytes,
			Method:           method,
			Decoded:          decoded,
		})
	}
	return block
}

func decodeDynamicStringAt(params []byte, offset uint64) (string, bool) {
	if offset > uint64(len(params)) || uint64(len(params))-offset < 32 {
		return "", false
	}
	strLen, err := parseWordUint(params[offset : offset+32])
	if err != nil {
		return "", false
	}
	start := offset + 32
	if strLen > uint64(len(params)) || start > uint64(len(params)) || uint64(len(params))-start < strLen {
		return "", false
	}
	return string(params[start : start+strLen]), true
}

func decodeAddressWord(output string) string {
	words, err := decodeWords(output)
	if err != nil || len(words) == 0 {
		return ""
	}
	addrBytes := words[0][12:32]
	allZero := true
	for _, b := range addrBytes {
		if b != 0 {
			allZero = false
			break
		}
	}
	if allZero {
		return ""
	}
	return "0x" + hex.EncodeToString(addrBytes)
}

func detectConsensus(mixHash string) string {
	trimmed := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(mixHash)), "0x")
	if trimmed == "" {
		return ""
	}
	raw, err := hex.DecodeString(trimmed)
	if err != nil {
		return ""
	}
	if strings.Contains(strings.ToLower(string(raw)), "byzantine") {
		return "QBFT"
	}
	return "EVM / PoA"
}

func parseHexInt64OrZero(raw string) int64 {
	v, err := parseHexInt64(raw)
	if err != nil {
		return 0
	}
	return v
}

func parseHexUint64OrZero(raw string) uint64 {
	value := strings.TrimSpace(strings.TrimPrefix(raw, "0x"))
	if value == "" {
		return 0
	}
	parsed, err := strconv.ParseUint(value, 16, 64)
	if err != nil {
		return 0
	}
	return parsed
}

func parseHexBigIntDecimal(raw string) string {
	value := strings.TrimSpace(strings.TrimPrefix(raw, "0x"))
	if value == "" {
		return "0"
	}
	n, ok := new(big.Int).SetString(value, 16)
	if !ok {
		return "0"
	}
	return n.String()
}
