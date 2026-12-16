/**
 * patches/remote_desktop/qr_decoder.js - BarcodeDetector QR scanner for live video & image files.
 */

function hasNativeBarcodeDetector() {
  return typeof window.BarcodeDetector === 'function';
}

function createQrDetector() {
  if (!hasNativeBarcodeDetector()) return null;
  try {
    return new window.BarcodeDetector({ formats: ['qr_code'] });
  } catch (_) {
    try {
      return new window.BarcodeDetector();
    } catch (__) {
      return null;
    }
  }
}

function detectQrFromSource(detector, source) {
  if (!detector || !source) return Promise.resolve(null);
  return detector.detect(source).then(function (codes) {
    if (Array.isArray(codes) && codes.length > 0) {
      for (var i = 0; i < codes.length; i++) {
        if (codes[i] && codes[i].rawValue) {
          return String(codes[i].rawValue).trim();
        }
      }
    }
    return null;
  }).catch(function () {
    return null;
  });
}

function scanQrFromImageFile(file) {
  var detector = createQrDetector();
  if (!detector || !file) {
    return Promise.reject(new Error('QR image scanning requires Android WebView BarcodeDetector support.'));
  }
  if (typeof createImageBitmap === 'function') {
    return createImageBitmap(file).then(function (bmp) {
      return detectQrFromSource(detector, bmp).finally(function () {
        if (bmp && typeof bmp.close === 'function') bmp.close();
      });
    });
  }
  return new Promise(function (resolve, reject) {
    var img = new Image();
    var objUrl = URL.createObjectURL(file);
    img.onload = function () {
      detectQrFromSource(detector, img).then(resolve, reject).finally(function () {
        URL.revokeObjectURL(objUrl);
      });
    };
    img.onerror = function () {
      URL.revokeObjectURL(objUrl);
      reject(new Error('Failed to load selected image'));
    };
    img.src = objUrl;
  });
}
