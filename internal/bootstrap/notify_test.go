package bootstrap

import (
	"reflect"
	"testing"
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
	if notifier, ok := Dependencies(nil).Notifier.(desktopSystemNotifier); !ok {
		t.Fatalf("Notifier = %T, want desktopSystemNotifier", notifier)
	}
}
