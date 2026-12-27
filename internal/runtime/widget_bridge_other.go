//go:build !darwin

package runtime

func syncPlatformWidgetSnapshot(_ string, _ WidgetSnapshot, _ bool) {}
