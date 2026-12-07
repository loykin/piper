package alerting

import "github.com/loykin/piper/internal/notify"

// SetOpenNotifier replaces how e opens a notifier, so the external engine
// tests (package alerting_test, which needs execstore and so cannot be an
// internal test) can capture deliveries.
func SetOpenNotifier(e *Engine, open func(string, map[string]string) (notify.Notifier, error)) {
	e.openNotifier = open
}
