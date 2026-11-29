package cli

// LegacyDependencies is the production wiring while its constructors still
// live in cli. T-132 moves them to internal/bootstrap one family at a time
// and then deletes this forwarder.
func LegacyDependencies() Dependencies {
	return Dependencies{Notifier: desktopSystemNotifier{}}
}
