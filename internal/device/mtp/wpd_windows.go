package mtp

import (
	"context"
	"errors"
	"io"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ABI: Windows SDK PortableDeviceApi.h, PortableDeviceTypes.h and
// PortableDevice.h. Vtable indices include IUnknown.
type wpd struct{}

func platform() backend { return wpd{} }

type com struct{ vtbl *[43]uintptr }
type property struct {
	format windows.GUID
	pid    uint32
}
type class struct{ clsid, iid windows.GUID }

func guid(s string) windows.GUID {
	g, err := windows.GUIDFromString("{" + s + "}")
	if err != nil {
		panic(err)
	}
	return g
}

var (
	createInstance  = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
	managerClass    = class{guid("0af10cec-2ecd-4b92-9581-34f6ae0637f3"), guid("a1567595-4c2f-4574-a6fa-ecef917b9a40")}
	deviceClass     = class{guid("f7c0039a-4762-488a-b4b3-760ef9a1ba9b"), guid("625e2df8-6392-4cf0-9ad1-3cfa5f17775c")}
	valuesClass     = class{guid("0c15d503-d017-47ce-9016-7b3f978721cc"), guid("6848f6f2-3155-4f86-b6f5-263eeeab3143")}
	keysClass       = class{guid("de2d022d-2480-43be-97f0-d1fa2cf98f4f"), guid("dada2357-e0ad-492e-98db-dd61c53ba353")}
	clientFmt       = guid("204d9f0c-2292-4080-9f42-40664e70f859")
	objectFmt       = guid("ef6b490d-5cd8-437a-affc-da8b60ee4a3c")
	storageFmt      = guid("01a3057a-74d6-4e80-bea7-dc4c212ce50a")
	folderType      = guid("27e2e392-a111-48e0-ab0c-e17705a05f85")
	storageCategory = guid("23f05bbc-15de-4c2a-a55b-a9af5ce412ef")
	category        = property{guid("8f052d93-abca-4fc5-a5ac-b01df4dbe598"), 2}
	resource        = property{guid("e81e79be-34f0-41bf-b53f-f1a06ae87842"), 0}
	parentKey       = property{objectFmt, 3}
	nameKey         = property{objectFmt, 4}
	persistentKey   = property{objectFmt, 5}
	typeKey         = property{objectFmt, 7}
	sizeKey         = property{objectFmt, 11}
	originalKey     = property{objectFmt, 12}
	capacityKey     = property{storageFmt, 4}
	freeKey         = property{storageFmt, 5}
)

func apartment(fn func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// S_FALSE means this thread was already initialized and must still
	// balance the successful call with CoUninitialize.
	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err != nil && !errors.Is(err, syscall.Errno(1)) {
		return err
	}
	defer windows.CoUninitialize()
	return fn()
}
func result(hr uintptr) error {
	if int32(hr) < 0 {
		return syscall.Errno(uint32(hr))
	}
	return nil
}
func (cl *class) new() (*com, error) {
	var out *com
	hr, _, _ := createInstance.Call(uintptr(unsafe.Pointer(&cl.clsid)), 0, 1, uintptr(unsafe.Pointer(&cl.iid)), uintptr(unsafe.Pointer(&out)))
	if err := result(hr); err != nil {
		return nil, err
	}
	if out == nil {
		return nil, errUnavailable
	}
	return out, nil
}

//go:uintptrescapes
func (p *com) call(slot int, args ...uintptr) error {
	hr, _, _ := syscall.SyscallN(p.vtbl[slot], append([]uintptr{uintptr(unsafe.Pointer(p))}, args...)...)
	return result(hr)
}
func (p *com) release() {
	if p != nil {
		syscall.SyscallN(p.vtbl[2], uintptr(unsafe.Pointer(p)))
	}
}
func (p *com) child(slot int) (*com, error) {
	var out *com
	err := p.call(slot, uintptr(unsafe.Pointer(&out)))
	if err == nil && out == nil {
		err = errUnavailable
	}
	return out, err
}

func take(p *uint16) string {
	if p == nil {
		return ""
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(p))
	return windows.UTF16PtrToString(p)
}
func (p *com) label(slot int, id *uint16) string {
	n := uint32(512)
	var buf [512]uint16
	if p.call(slot, uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))) != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:])
}

func (wpd) devices() ([]endpoint, error) {
	var found []endpoint
	err := apartment(func() error {
		mgr, err := managerClass.new()
		if err != nil {
			return err
		}
		defer mgr.release()
		var n uint32
		if err = mgr.call(3, 0, uintptr(unsafe.Pointer(&n))); err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
		if n > 1024 {
			return errUnavailable
		}
		ids := make([]*uint16, n)
		err = mgr.call(3, uintptr(unsafe.Pointer(&ids[0])), uintptr(unsafe.Pointer(&n)))
		for _, ptr := range ids {
			if ptr == nil {
				continue
			}
			id := windows.UTF16PtrToString(ptr)
			if err == nil && strings.Contains(strings.ToLower(id), "vid_1949&") {
				label := mgr.label(5, ptr)
				if !likelyKindle(id, label) {
					label = mgr.label(6, ptr)
				}
				if likelyKindle(id, label) {
					found = append(found, endpoint{id, label})
				}
			}
			windows.CoTaskMemFree(unsafe.Pointer(ptr))
		}
		return err
	})
	return found, err
}

type link struct{ content, props, keys *com }

func (wpd) withDevice(ep endpoint, fn func(session) error) error {
	return connect(ep, windows.GENERIC_READ, fn)
}

func connect(ep endpoint, access uint32, fn func(session) error) error {
	return apartment(func() error {
		dev, err := deviceClass.new()
		if err != nil {
			return err
		}
		defer dev.release()
		client, err := valuesClass.new()
		if err != nil {
			return err
		}
		defer client.release()
		name, _ := windows.UTF16PtrFromString("Calibreno")
		key := property{clientFmt, 2}
		if err = client.call(7, uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(name))); err != nil {
			return err
		}
		// WPD_CLIENT_DESIRED_ACCESS. Discovery and reading stay read-only.
		key = property{clientFmt, 9}
		if err = client.call(9, uintptr(unsafe.Pointer(&key)), uintptr(access)); err != nil {
			return err
		}
		id, err := windows.UTF16PtrFromString(ep.id)
		if err != nil {
			return err
		}
		if err = dev.call(3, uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(client))); err != nil {
			return err
		}
		defer dev.call(8)
		content, err := dev.child(5)
		if err != nil {
			return err
		}
		defer content.release()
		props, err := content.child(4)
		if err != nil {
			return err
		}
		defer props.release()
		keys, err := keysClass.new()
		if err != nil {
			return err
		}
		defer keys.release()
		for _, k := range []property{parentKey, nameKey, persistentKey, typeKey, sizeKey, originalKey, category, capacityKey, freeKey, accessKey, deleteKey} {
			if err = keys.call(5, uintptr(unsafe.Pointer(&k))); err != nil {
				return err
			}
		}
		return fn(link{content, props, keys})
	})
}

func (v *com) text(k property) string {
	var value *uint16
	if v.call(8, uintptr(unsafe.Pointer(&k)), uintptr(unsafe.Pointer(&value))) != nil {
		return ""
	}
	return take(value)
}
func (v *com) number(k property) int64 {
	var n uint64
	if v.call(14, uintptr(unsafe.Pointer(&k)), uintptr(unsafe.Pointer(&n))) != nil {
		return -1
	}
	return int64(n)
}
func (v *com) is(k property, g windows.GUID) bool {
	var out windows.GUID
	return v.call(28, uintptr(unsafe.Pointer(&k)), uintptr(unsafe.Pointer(&out))) == nil && out == g
}

func (l link) lookup(id string) (object, error) {
	key, err := windows.UTF16PtrFromString(id)
	if err != nil {
		return object{}, err
	}
	var values *com
	if err = l.props.call(5, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(l.keys)), uintptr(unsafe.Pointer(&values))); err != nil {
		return object{}, err
	}
	if values == nil {
		return object{}, errUnavailable
	}
	defer values.release()
	o := object{id: id, parent: values.text(parentKey), name: values.text(originalKey), persistent: values.text(persistentKey), folder: values.is(typeKey, folderType), storage: values.is(category, storageCategory)}
	if o.name == "" {
		o.name = values.text(nameKey)
	}
	if o.storage {
		var access uint32
		o.writable = values.call(10, uintptr(unsafe.Pointer(&accessKey)), uintptr(unsafe.Pointer(&access))) == nil && access == 0
		o.folder = true
		o.free, o.total = values.number(freeKey), values.number(capacityKey)
	} else if !o.folder {
		var allowed int32
		o.deletable = values.call(24, uintptr(unsafe.Pointer(&deleteKey)), uintptr(unsafe.Pointer(&allowed))) == nil && allowed != 0
		o.size = values.number(sizeKey)
	}
	return o, nil
}

func (l link) children(ctx context.Context, id string) ([]object, error) {
	parent, err := windows.UTF16PtrFromString(id)
	if err != nil {
		return nil, err
	}
	var enum *com
	if err = l.content.call(3, 0, uintptr(unsafe.Pointer(parent)), 0, uintptr(unsafe.Pointer(&enum))); err != nil {
		return nil, err
	}
	if enum == nil {
		return nil, errUnavailable
	}
	defer enum.release()
	var objects []object
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var ptrs [32]*uint16
		var n uint32
		err := enum.call(3, uintptr(len(ptrs)), uintptr(unsafe.Pointer(&ptrs[0])), uintptr(unsafe.Pointer(&n)))
		var ids []string
		for _, p := range ptrs {
			if p != nil {
				ids = append(ids, take(p))
			}
		}
		if err != nil {
			return nil, err
		}
		if int(n) != len(ids) || len(objects)+len(ids) > 100000 {
			return nil, errUnavailable
		}
		if n == 0 {
			return objects, nil
		}
		for _, key := range ids {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			o, err := l.lookup(key)
			if err != nil {
				return nil, err
			}
			objects = append(objects, o)
		}
	}
}

func (l link) read(ctx context.Context, id string, w io.Writer) error {
	transfer, err := l.content.child(5)
	if err != nil {
		return err
	}
	defer transfer.release()
	key, err := windows.UTF16PtrFromString(id)
	if err != nil {
		return err
	}
	var stream *com
	var optimal uint32
	// IPortableDeviceResources::GetStream, WPD_RESOURCE_DEFAULT, STGM_READ.
	if err = transfer.call(5, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&resource)), 0, uintptr(unsafe.Pointer(&optimal)), uintptr(unsafe.Pointer(&stream))); err != nil {
		return err
	}
	if stream == nil {
		return errUnavailable
	}
	defer stream.release()
	if optimal == 0 {
		optimal = 64 << 10
	}
	buf := make([]byte, min(optimal, 1<<20))
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var n uint32
		if err := stream.call(3, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&n))); err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
		if int(n) > len(buf) {
			return io.ErrShortBuffer
		}
		if _, err = w.Write(buf[:n]); err != nil {
			return err
		}
	}
}
