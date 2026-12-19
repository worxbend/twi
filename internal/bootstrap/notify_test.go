package bootstrap

import (
	"reflect"
	"testing"

	"github.com/worxbend/twi/internal/app"
)

// Every dependency is wired: cli calls each one without a nil check.
func TestDependenciesWireEveryAdapter(t *testing.T) {
	t.Parallel()
	deps := reflect.ValueOf(Dependencies(nil))
	for i := range deps.NumField() {
		if deps.Field(i).IsNil() {
			t.Errorf("Dependencies().%s is nil", deps.Type().Field(i).Name)
		}
	}
}

func TestDependenciesNotifyOnTheDesktop(t *testing.T) {
	t.Parallel()
	notifier, ok := Dependencies(nil).Notifier.(desktopSystemNotifier)
	if !ok {
		t.Fatalf("Notifier = %T, want desktopSystemNotifier", Dependencies(nil).Notifier)
	}
	if _, ok := any(notifier).(app.SystemNotifierAvailability); !ok {
		t.Fatalf("Notifier %T does not implement app.SystemNotifierAvailability", notifier)
	}
}
