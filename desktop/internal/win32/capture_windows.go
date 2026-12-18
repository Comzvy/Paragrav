//go:build windows

package win32

import (
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"unsafe"
)

// CaptureWindowImage renders the current visual contents of hwnd (including
// DirectComposition / WebView2 layers via PW_RENDERFULLCONTENT) into an
// in-memory opaque *image.NRGBA.
func CaptureWindowImage(hwnd uintptr) (*image.NRGBA, error) {
	if hwnd == 0 {
		return nil, errors.New("win32: cannot capture screenshot of zero HWND")
	}

	var rc winRect
	r, _, err := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	if r == 0 {
		return nil, fmt.Errorf("win32: GetWindowRect failed: %w", err)
	}

	width := int(rc.Right - rc.Left)
	height := int(rc.Bottom - rc.Top)
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("win32: invalid window bounds %dx%d", width, height)
	}

	hdcScreen, _, _ := procGetDC.Call(0)
	if hdcScreen == 0 {
		return nil, errors.New("win32: GetDC(0) failed")
	}
	defer procReleaseDC.Call(0, hdcScreen)

	hdcMem, _, _ := procCreateCompatibleDC.Call(hdcScreen)
	if hdcMem == 0 {
		return nil, errors.New("win32: CreateCompatibleDC failed")
	}
	defer procDeleteDC.Call(hdcMem)

	var bmi bitmapInfo
	bmi.BmiHeader.BiSize = uint32(unsafe.Sizeof(bmi.BmiHeader))
	bmi.BmiHeader.BiWidth = int32(width)
	bmi.BmiHeader.BiHeight = -int32(height) // negative height = top-down DIB
	bmi.BmiHeader.BiPlanes = 1
	bmi.BmiHeader.BiBitCount = 32
	bmi.BmiHeader.BiCompression = biRGB

	var bitsPtr unsafe.Pointer
	hBitmap, _, _ := procCreateDIBSection.Call(
		hdcMem,
		uintptr(unsafe.Pointer(&bmi)),
		dibRGBColors,
		uintptr(unsafe.Pointer(&bitsPtr)),
		0,
		0,
	)
	if hBitmap == 0 || bitsPtr == nil {
		return nil, errors.New("win32: CreateDIBSection failed")
	}
	defer procDeleteObject.Call(hBitmap)

	oldObj, _, _ := procSelectObject.Call(hdcMem, hBitmap)
	if oldObj != 0 {
		defer procSelectObject.Call(hdcMem, oldObj)
	}

	// PW_RENDERFULLCONTENT (2) captures DirectComposition / WebView2 GPU frames.
	captured, _, _ := procPrintWindow.Call(hwnd, hdcMem, pwRenderFullContent)
	if captured == 0 {
		captured, _, _ = procPrintWindow.Call(hwnd, hdcMem, 0)
	}
	if captured == 0 {
		blt, _, bltErr := procBitBlt.Call(
			hdcMem,
			0,
			0,
			uintptr(width),
			uintptr(height),
			hdcScreen,
			uintptr(rc.Left),
			uintptr(rc.Top),
			srccopy|captureblt,
		)
		if blt == 0 {
			return nil, fmt.Errorf("win32: PrintWindow and BitBlt both failed: %w", bltErr)
		}
	}

	_, _, _ = procGdiFlush.Call()

	byteLen := width * height * 4
	raw := unsafe.Slice((*byte)(bitsPtr), byteLen)
	img := image.NewNRGBA(image.Rect(0, 0, width, height))

	// Convert top-down BGRA -> RGBA (opaque alpha = 0xFF because GDI leaves alpha 0).
	pix := img.Pix
	for i := 0; i < byteLen; i += 4 {
		pix[i+0] = raw[i+2] // R
		pix[i+1] = raw[i+1] // G
		pix[i+2] = raw[i+0] // B
		pix[i+3] = 0xFF     // A
	}

	return img, nil
}

// CaptureWindowPNG captures hwnd and writes a PNG file to outPath atomically.
func CaptureWindowPNG(hwnd uintptr, outPath string) error {
	if outPath == "" {
		return errors.New("win32: output PNG path is empty")
	}
	img, err := CaptureWindowImage(hwnd)
	if err != nil {
		return err
	}

	dir := filepath.Dir(outPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("win32: mkdir %q: %w", dir, err)
	}

	tmpPath := outPath + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("win32: create temp png: %w", err)
	}
	encErr := png.Encode(f, img)
	closeErr := f.Close()
	if encErr != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("win32: encode png: %w", encErr)
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("win32: close png: %w", closeErr)
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("win32: commit png %q: %w", outPath, err)
	}
	return nil
}
