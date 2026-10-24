package groupconfig

import (
	"github.com/zightch/frp/frps/internal/settings/entrycerts"
	"github.com/zightch/frp/frps/internal/system"
)

func NewService(options Options) *Service {
	if options.Store == nil {
		return nil
	}

	return &Service{
		store:      options.Store,
		network:    options.Network,
		refresher:  options.RuntimeRefresher,
		runtime:    options.RuntimeStatus,
		entryCerts: entrycerts.NewService(options.Store, entrycerts.ServiceOptions{}),
	}
}

func (s *Service) ListLocalIPs() ([]LocalIPView, error) {
	if s == nil || s.network == nil {
		return nil, &Error{Status: 503, Message: "local network snapshot is unavailable"}
	}

	snapshot := s.network.Current()
	items := make([]LocalIPView, 0, len(snapshot.AvailableIPs)+3)
	items = append(items,
		LocalIPView{Addr: system.Any, Family: "any", Standard: system.Any},
		LocalIPView{Addr: system.AnyIPv4, Family: "ipv4", Standard: system.AnyIPv4},
		LocalIPView{Addr: system.AnyIPv6, Family: "ipv6", Standard: system.AnyIPv6},
	)

	for _, ip := range snapshot.AvailableIPs {
		normalized, err := system.NormalizeListenIP(ip.Addr)
		if err != nil {
			continue
		}
		items = append(items, LocalIPView{
			Addr:     ip.Addr,
			Family:   string(ip.Family),
			Standard: normalized,
		})
	}

	return items, nil
}

func (s *Service) refreshGroups(groupIDs ...int64) {
	if s == nil || s.refresher == nil {
		return
	}

	seen := make(map[int64]struct{}, len(groupIDs))
	for _, groupID := range groupIDs {
		if groupID <= 0 {
			continue
		}
		if _, ok := seen[groupID]; ok {
			continue
		}
		seen[groupID] = struct{}{}
		s.refresher.RefreshGroup(groupID)
	}
}
