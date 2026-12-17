package mtp

import (
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Exercise native COM activation and vtable signatures without opening a
// physical reader. Some Windows editions do not include the WPD components.
func TestNativeWPD(t *testing.T) {
	err := apartment(func() error {
		v, err := valuesClass.new()
		if err != nil {
			t.Skipf("WPD unavailable: %v", err)
		}
		defer v.release()
		s, _ := windows.UTF16PtrFromString("阅读测试")
		if err := v.call(7, uintptr(unsafe.Pointer(&nameKey)), uintptr(unsafe.Pointer(s))); err != nil {
			return err
		}
		if v.text(nameKey) != "阅读测试" {
			t.Fatal("WPD string round trip")
		}
		keys, err := keysClass.new()
		if err != nil {
			return err
		}
		defer keys.release()
		if err := keys.call(5, uintptr(unsafe.Pointer(&parentKey))); err != nil {
			return err
		}
		device, err := deviceClass.new()
		if err != nil {
			return err
		}
		device.release()
		props, err := fileProperties("parent", "测试.pdf", 1<<33)
		if err != nil {
			return err
		}
		defer props.release()
		if props.text(originalKey) != "测试.pdf" || props.number(sizeKey) != 1<<33 || !props.is(formatKey, unspecified) {
			t.Fatal("WPD new book properties")
		}
		ids, err := deletionIDs("temporary-id")
		if err != nil {
			return err
		}
		defer ids.release()
		var count uint32
		if err = ids.call(3, uintptr(unsafe.Pointer(&count))); err != nil {
			return err
		}
		if count != 1 {
			t.Fatal("expected a single WPD object")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (wpd{}).devices(); err != nil {
		t.Fatal(err)
	}
}
