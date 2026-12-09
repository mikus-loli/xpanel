// Package xstats 通过 gRPC 读取 Xray-core 的本地 StatsService。
//
// 为了不引入 xray-core 整个模块（其 v26 版本的 go.mod 模块路径与 tag 不匹配），
// 这里用 grpc 的 raw codec + 手写 protobuf 编解码，只实现 QueryStats 一个 RPC。
package xstats

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

type rawBytes []byte

type rawCodec struct{}

func (rawCodec) Marshal(v any) ([]byte, error) {
	b, ok := v.(*rawBytes)
	if !ok {
		return nil, fmt.Errorf("xstats: 不支持的请求类型 %T", v)
	}
	return *b, nil
}

func (rawCodec) Unmarshal(data []byte, v any) error {
	b, ok := v.(*rawBytes)
	if !ok {
		return fmt.Errorf("xstats: 不支持的响应类型 %T", v)
	}
	*b = append((*b)[:0], data...)
	return nil
}

func (rawCodec) Name() string { return "proto" }

// Traffic 是一个账号的累计流量（字节）。
type Traffic struct {
	Up   int64
	Down int64
}

// QueryUserStats 拉取所有 user>>> 计数器的累计值，key 是 xray 里的 email（即用户 UUID）。
func QueryUserStats(ctx context.Context, addr string) (map[string]Traffic, error) {
	conn, err := grpc.NewClient(addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.ForceCodec(rawCodec{})),
	)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	req := encodeQueryStats("user>>>", false)
	var resp rawBytes
	if err := conn.Invoke(ctx, "/xray.app.stats.command.StatsService/QueryStats", &req, &resp); err != nil {
		return nil, err
	}
	return decodeQueryStats(resp)
}

func encodeQueryStats(pattern string, reset bool) rawBytes {
	var b []byte
	b = appendBytesField(b, 1, []byte(pattern))
	_ = reset // 只读不清空；清零由面板侧做基线管理
	return b
}

func decodeQueryStats(raw []byte) (map[string]Traffic, error) {
	out := map[string]Traffic{}
	// QueryStatsResponse: repeated Stat stat = 1;
	for len(raw) > 0 {
		tag, n := binary.Uvarint(raw)
		if n <= 0 {
			return nil, errors.New("xstats: 响应编码错误")
		}
		raw = raw[n:]
		field := int(tag >> 3)
		wire := int(tag & 7)
		switch {
		case field == 1 && wire == 2:
			l, m := binary.Uvarint(raw)
			if m <= 0 || int(l) > len(raw[m:]) {
				return nil, errors.New("xstats: 响应长度错误")
			}
			stat := raw[m : m+int(l)]
			raw = raw[m+int(l):]
			name, value, err := decodeStat(stat)
			if err != nil {
				continue
			}
			addStat(out, name, value)
		case wire == 0:
			_, m := binary.Uvarint(raw)
			if m <= 0 {
				return nil, errors.New("xstats: 响应 varint 错误")
			}
			raw = raw[m:]
		case wire == 2:
			l, m := binary.Uvarint(raw)
			if m <= 0 || int(l) > len(raw[m:]) {
				return nil, errors.New("xstats: 响应长度错误")
			}
			raw = raw[m+int(l):]
		case wire == 5:
			raw = raw[4:]
		case wire == 1:
			raw = raw[8:]
		default:
			return nil, fmt.Errorf("xstats: 未知 wire type %d", wire)
		}
	}
	return out, nil
}

func decodeStat(b []byte) (string, int64, error) {
	var name string
	var value int64
	for len(b) > 0 {
		tag, n := binary.Uvarint(b)
		if n <= 0 {
			return "", 0, errors.New("bad stat")
		}
		b = b[n:]
		field := int(tag >> 3)
		wire := int(tag & 7)
		if wire != 2 && wire != 0 {
			return "", 0, errors.New("bad stat wire")
		}
		if wire == 2 {
			l, m := binary.Uvarint(b)
			if m <= 0 || int(l) > len(b[m:]) {
				return "", 0, errors.New("bad stat len")
			}
			if field == 1 {
				name = string(b[m : m+int(l)])
			}
			b = b[m+int(l):]
			continue
		}
		v, m := binary.Uvarint(b)
		if m <= 0 {
			return "", 0, errors.New("bad stat varint")
		}
		if field == 2 {
			value = int64(v)
		}
		b = b[m:]
	}
	return name, value, nil
}

func addStat(out map[string]Traffic, name string, value int64) {
	parts := strings.Split(name, ">>>")
	// user>>>EMAIL>>>traffic>>>uplink|downlink
	if len(parts) != 4 || parts[0] != "user" || parts[2] != "traffic" {
		return
	}
	t := out[parts[1]]
	switch parts[3] {
	case "uplink":
		t.Up += value
	case "downlink":
		t.Down += value
	default:
		return
	}
	out[parts[1]] = t
}

func appendBytesField(b []byte, field int, v []byte) []byte {
	b = binary.AppendUvarint(b, uint64(field)<<3|2)
	b = binary.AppendUvarint(b, uint64(len(v)))
	return append(b, v...)
}

func appendVarintField(b []byte, field int, v uint64) []byte {
	b = binary.AppendUvarint(b, uint64(field)<<3)
	return binary.AppendUvarint(b, v)
}
