package repo

import (
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	controldomainruntime "github.com/zightch/frp/frps/internal/control/domain/runtime"
	"github.com/zightch/frp/frps/internal/storage"
	"github.com/zightch/frp/frps/internal/system"
	"github.com/zightch/frp/frps/pkg/protocol"
	"github.com/zightch/frp/frps/pkg/ratepolicy"
)

type SQLRepository struct {
	store *storage.SQL
}

func NewSQLRepository(store *storage.SQL) *SQLRepository {
	return &SQLRepository{
		store: store,
	}
}

func decodeTunnelProtocol(value string) (uint8, error) {
	proto := controldomainruntime.ProtocolValue(value)
	if proto == 0 {
		return 0, fmt.Errorf("unsupported tunnel protocol %q", value)
	}
	return proto, nil
}

func decodeTunnelRatePolicyMode(value string) (uint8, error) {
	switch mode, err := ratepolicy.ParseMode(value); {
	case err != nil:
		return 0, err
	case mode == ratepolicy.ModeIndependent:
		return protocol.RatePolicyModeIndependent, nil
	case mode == ratepolicy.ModeShared:
		return protocol.RatePolicyModeShared, nil
	default:
		return 0, fmt.Errorf("unsupported rate policy mode %q", value)
	}
}

func decodeTunnelFlags(remoteType string, enabled bool, remoteStart, remoteEnd, localStart, localEnd int64) (uint8, error) {
	if !protocol.ValidTunnelPort(remoteStart) || !protocol.ValidTunnelPort(remoteEnd) || !protocol.ValidTunnelPort(localStart) || !protocol.ValidTunnelPort(localEnd) {
		return 0, fmt.Errorf("tunnel ports must be between 1 and 65535")
	}
	if remoteEnd < remoteStart || localEnd < localStart {
		return 0, fmt.Errorf("tunnel range end must be greater than or equal to start")
	}

	var flags uint8
	if enabled {
		flags |= protocol.TunnelFlagEnabled
	}

	switch strings.ToLower(strings.TrimSpace(remoteType)) {
	case "single":
		if remoteStart != remoteEnd || localStart != localEnd {
			return 0, fmt.Errorf("single tunnel must use identical start and end ports")
		}
	case "range":
		if (remoteEnd - remoteStart) != (localEnd - localStart) {
			return 0, fmt.Errorf("remote and local port ranges must be aligned")
		}
		flags |= protocol.TunnelFlagRange
	default:
		return 0, fmt.Errorf("unsupported remote_type %q", remoteType)
	}

	return flags, nil
}

func decodeStoredEffectiveIP(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}

	normalized, err := system.NormalizeListenIP(value)
	if err != nil {
		return value
	}
	return normalized
}

func decodeHex32(value string) ([32]byte, error) {
	var decoded [32]byte
	raw, err := hex.DecodeString(strings.TrimSpace(value))
	if err != nil {
		return decoded, err
	}
	if len(raw) != len(decoded) {
		return decoded, fmt.Errorf("expected 32 bytes, got %d", len(raw))
	}
	copy(decoded[:], raw)
	return decoded, nil
}

func configVersion(updatedAt time.Time) uint64 {
	if updatedAt.IsZero() {
		return 1
	}
	if updatedAt.UTC().UnixMicro() <= 0 {
		return 1
	}
	return uint64(updatedAt.UTC().UnixMicro())
}

func unixMillis(value time.Time) uint64 {
	if value.IsZero() || value.UTC().UnixMilli() < 0 {
		return 0
	}
	return uint64(value.UTC().UnixMilli())
}

func latestTime(left, right time.Time) time.Time {
	if left.Before(right) {
		return right
	}
	return left
}

func rowTime(row storage.Row, key string) time.Time {
	value, ok := storage.RowValue(row, key)
	if !ok || value == nil {
		return time.Time{}
	}

	switch typed := value.(type) {
	case time.Time:
		return typed.UTC()
	case string:
		return storage.ParseTimestamp(typed)
	case []byte:
		return storage.ParseTimestamp(string(typed))
	default:
		return storage.ParseTimestamp(fmt.Sprint(typed))
	}
}
