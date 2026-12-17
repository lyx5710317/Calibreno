package mtp

import (
	"context"
	"io"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	accessKey     = property{storageFmt, 11}
	deleteKey     = property{objectFmt, 26}
	formatKey     = property{objectFmt, 6}
	genericFile   = guid("0085e0a6-8d34-45d7-bc5c-447e59c73d48")
	unspecified   = guid("30000000-ae6c-4804-98ba-c57b46965fe7")
	streamIID     = guid("88e04db3-1012-4d64-9996-f703a950d3f4")
	variantsClass = class{guid("08a99e2f-6d6d-4b80-af5a-baf2bcbe4cb9"), guid("89b2e422-4f1b-4316-bcef-a44afea83eb3")}
)

// Only the user-initiated transfer and removal paths call withWrite.
func (wpd) withWrite(ep endpoint, fn func(writeSession) error) error {
	return connect(ep, windows.GENERIC_READ|windows.GENERIC_WRITE, func(c session) error {
		return fn(c.(link))
	})
}

func (v *com) setText(k property, s string) error {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		return err
	}
	return v.call(7, uintptr(unsafe.Pointer(&k)), uintptr(unsafe.Pointer(p)))
}

func fileProperties(parent, name string, n int64) (*com, error) {
	v, err := valuesClass.new()
	if err != nil {
		return nil, err
	}
	for _, key := range []property{parentKey, nameKey, originalKey} {
		text := name
		if key == parentKey {
			text = parent
		}
		if err = v.setText(key, text); err != nil {
			v.release()
			return nil, err
		}
	}
	if unsafe.Sizeof(uintptr(0)) == 4 {
		err = v.call(13, uintptr(unsafe.Pointer(&sizeKey)), uintptr(n), uintptr(n>>32))
	} else {
		err = v.call(13, uintptr(unsafe.Pointer(&sizeKey)), uintptr(n))
	}
	if err == nil {
		err = v.call(27, uintptr(unsafe.Pointer(&typeKey)), uintptr(unsafe.Pointer(&genericFile)))
	}
	if err == nil {
		err = v.call(27, uintptr(unsafe.Pointer(&formatKey)), uintptr(unsafe.Pointer(&unspecified)))
	}
	if err != nil {
		v.release()
		return nil, err
	}
	return v, nil
}

// CreateObjectWithPropertiesAndData makes a new object. Query the data
// stream before writing so an unsupported driver cannot commit a blind send.
func (l link) create(ctx context.Context, parent, name string, size int64, r io.Reader) (string, error) {
	props, err := fileProperties(parent, name, size)
	if err != nil {
		return "", err
	}
	defer props.release()
	var stream *com
	var optimal uint32
	if err = l.content.call(7, uintptr(unsafe.Pointer(props)), uintptr(unsafe.Pointer(&stream)), uintptr(unsafe.Pointer(&optimal)), 0); err != nil {
		return "", err
	}
	if stream == nil {
		return "", errUnavailable
	}
	defer stream.release()
	committed := false
	defer func() {
		if !committed {
			_ = stream.call(9)
		}
	}()
	var data *com
	if err = stream.call(0, uintptr(unsafe.Pointer(&streamIID)), uintptr(unsafe.Pointer(&data))); err != nil {
		return "", err
	}
	if data == nil {
		return "", errUnavailable
	}
	defer data.release()
	if optimal == 0 {
		optimal = 64 << 10
	}
	buf := make([]byte, min(optimal, 1<<20))
	for size > 0 {
		if err = ctx.Err(); err != nil {
			return "", err
		}
		chunk := buf[:min(size, int64(len(buf)))]
		if _, err = io.ReadFull(r, chunk); err != nil {
			return "", err
		}
		var written uint32
		if err = stream.call(4, uintptr(unsafe.Pointer(&chunk[0])), uintptr(len(chunk)), uintptr(unsafe.Pointer(&written))); err != nil {
			return "", err
		}
		if int(written) != len(chunk) {
			return "", io.ErrShortWrite
		}
		size -= int64(written)
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if err = stream.call(8, 0); err != nil {
		return "", err
	}
	committed = true
	var id *uint16
	if err = data.call(14, uintptr(unsafe.Pointer(&id))); err != nil {
		return "", err
	}
	return take(id), nil
}

// PROPVARIANT's union is two pointer widths and starts at offset eight.
// Add copies the borrowed string into the collection.
func deletionIDs(id string) (*com, error) {
	p, err := windows.UTF16PtrFromString(id)
	if err != nil {
		return nil, err
	}
	ids, err := variantsClass.new()
	if err != nil {
		return nil, err
	}
	variant := struct {
		vt       uint16
		reserved [3]uint16
		value    *uint16
		extra    uintptr
	}{vt: 31, value: p}
	if err = ids.call(5, uintptr(unsafe.Pointer(&variant))); err != nil {
		ids.release()
		return nil, err
	}
	return ids, nil
}

func (l link) removeOne(id string) error {
	ids, err := deletionIDs(id)
	if err != nil {
		return err
	}
	defer ids.release()
	// PORTABLE_DEVICE_DELETE_NO_RECURSION. The caller also enumerates the
	// parent after Delete, including when COM reports partial success.
	return l.content.call(8, 0, uintptr(unsafe.Pointer(ids)), 0)
}
