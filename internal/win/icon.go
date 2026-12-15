package win

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procPrivateExtractIconsW = user32.NewProc("PrivateExtractIconsW")
	procDestroyIcon          = user32.NewProc("DestroyIcon")
	procGetIconInfo          = user32.NewProc("GetIconInfo")
	procGetDC                = user32.NewProc("GetDC")
	procReleaseDC            = user32.NewProc("ReleaseDC")
	procLoadImageW           = user32.NewProc("LoadImageW")
	procGetSystemMetrics     = user32.NewProc("GetSystemMetrics")
	procGetDIBits            = gdi32.NewProc("GetDIBits")
	procDeleteObject         = gdi32.NewProc("DeleteObject")
)

type iconInfo struct {
	fIcon    int32
	xHotspot uint32
	yHotspot uint32
	hbmMask  windows.Handle
	hbmColor windows.Handle
}

type bitmapInfoHeader struct {
	size          uint32
	width         int32
	height        int32
	planes        uint16
	bitCount      uint16
	compression   uint32
	sizeImage     uint32
	xPelsPerMeter int32
	yPelsPerMeter int32
	clrUsed       uint32
	clrImportant  uint32
}

// ExtractIconToICO copies the first icon of exePath into a standalone,
// full-colour .ico at icoPath.
//
// Why: the Claude exe lives under WindowsApps\Claude_<version>\..., and that
// folder is deleted on every update, so anything pointing its icon at the exe
// goes blank afterwards. A copy at a stable path survives.
//
// The .ico is written by hand as one 32-bit PNG image (the Vista+ format):
// rendering the HICON's colour bitmap keeps colour and alpha. Saving the HICON
// through a "save icon" API instead tends to keep only the 1-bit mask, which
// gives a grey icon.
func ExtractIconToICO(exePath, icoPath string, size int) error {
	img, err := extractIconImage(exePath, size)
	if err != nil {
		return err
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		return err
	}
	dim := byte(0) // 0 means 256
	if w := img.Bounds().Dx(); w < 256 {
		dim = byte(w)
	}
	var out bytes.Buffer
	for _, v := range []any{
		uint16(0), uint16(1), uint16(1), // reserved, type=icon, count
		dim, dim, byte(0), byte(0), // width, height, palette, reserved
		uint16(1), uint16(32), // planes, bpp
		uint32(pngBuf.Len()), uint32(22), // size, offset
	} {
		_ = binary.Write(&out, binary.LittleEndian, v)
	}
	out.Write(pngBuf.Bytes())
	return os.WriteFile(icoPath, out.Bytes(), 0o644)
}

func extractIconImage(exePath string, size int) (image.Image, error) {
	var hicon windows.Handle
	var id uint32
	file := u16(exePath)
	n, _, _ := procPrivateExtractIconsW.Call(uintptr(unsafe.Pointer(file)), 0,
		uintptr(size), uintptr(size), uintptr(unsafe.Pointer(&hicon)), uintptr(unsafe.Pointer(&id)), 1, 0)
	if n == 0 || n == 0xFFFFFFFF || hicon == 0 {
		return nil, errors.New("no icon found in " + exePath)
	}
	defer procDestroyIcon.Call(uintptr(hicon))

	var info iconInfo
	if r, _, err := procGetIconInfo.Call(uintptr(hicon), uintptr(unsafe.Pointer(&info))); r == 0 {
		return nil, err
	}
	defer procDeleteObject.Call(uintptr(info.hbmMask))
	if info.hbmColor == 0 {
		return nil, errors.New("monochrome icon")
	}
	defer procDeleteObject.Call(uintptr(info.hbmColor))

	color32, w, h, err := dibBits(info.hbmColor)
	if err != nil {
		return nil, err
	}
	mask, _, _, _ := dibBits(info.hbmMask)

	hasAlpha := false
	for i := 3; i < len(color32); i += 4 {
		if color32[i] != 0 {
			hasAlpha = true
			break
		}
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := (y*w + x) * 4
			a := color32[i+3]
			if !hasAlpha {
				// Old-style icon: the AND mask says which pixels are transparent.
				a = 255
				if mask != nil && len(mask) > i && mask[i] != 0 {
					a = 0
				}
			}
			img.SetNRGBA(x, y, color.NRGBA{R: color32[i+2], G: color32[i+1], B: color32[i], A: a})
		}
	}
	return img, nil
}

// dibBits reads a bitmap as top-down 32-bit BGRA.
func dibBits(hbm windows.Handle) ([]byte, int, int, error) {
	hdc, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, hdc)

	// First call fills in the dimensions.
	bi := bitmapInfoHeader{size: uint32(unsafe.Sizeof(bitmapInfoHeader{}))}
	var hdr struct {
		bitmapInfoHeader
		colors [256]uint32
	}
	hdr.bitmapInfoHeader = bi
	if r, _, err := procGetDIBits.Call(hdc, uintptr(hbm), 0, 0, 0, uintptr(unsafe.Pointer(&hdr)), 0); r == 0 {
		return nil, 0, 0, err
	}
	w, h := int(hdr.width), int(hdr.height)
	if h < 0 {
		h = -h
	}
	hdr.bitmapInfoHeader = bitmapInfoHeader{
		size: bi.size, width: int32(w), height: -int32(h), planes: 1, bitCount: 32,
	}
	buf := make([]byte, w*h*4)
	if r, _, err := procGetDIBits.Call(hdc, uintptr(hbm), 0, uintptr(h),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&hdr)), 0); r == 0 {
		return nil, 0, 0, err
	}
	return buf, w, h, nil
}

// LoadIcon loads an .ico (PNG-based ones included) at the small-icon size the
// notification area uses. Returns 0 when it cannot.
func LoadIcon(icoPath string) windows.Handle {
	cx, _, _ := procGetSystemMetrics.Call(49) // SM_CXSMICON
	file := u16(icoPath)
	h, _, _ := procLoadImageW.Call(0, uintptr(unsafe.Pointer(file)), 1 /* IMAGE_ICON */, cx, cx, 0x10 /* LR_LOADFROMFILE */)
	return windows.Handle(h)
}
