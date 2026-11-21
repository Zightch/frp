package ratepolicy

func NewService(options Options) *Service {
	if options.Store == nil {
		return nil
	}

	return &Service{
		store:     options.Store,
		refresher: options.RuntimeRefresher,
	}
}
