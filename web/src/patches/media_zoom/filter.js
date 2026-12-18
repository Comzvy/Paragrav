/**
 * patches/media_zoom/filter.js - Strict DOM filtering for tap-to-inspect inline
 * images and inline SVG diagrams, plus safe SVG serialization.
 *
 * Ensures UI icons, avatars, badges, buttons, small decorative graphics (<= 48px),
 * interactive controls, and media that already opens upstream media-modal are
 * never hijacked.
 */

var MZ_EXCLUDED_CONTAINER_SELECTOR = [
  '[data-testid="media-modal"]',
  '.agy-mz-overlay',
  '[data-testid="zoomable-media-viewport"]',
  '[data-testid="image-file-viewer"]',
  '[data-testid="media-modal-video-player"]',
  '.xterm',
  '.monaco-editor',
  '.pdf-sdk-root',
  '[data-testid="pdf-viewport"]',
  '[data-testid="input-attachment"]',
  '[data-testid="media-modal-side-panel"]',
  '.agy-ai-backdrop',
  '.agy-ga-backdrop',
  '.agy-cat-backdrop',
  '.agy-remote-backdrop',
  '.agy-picker-backdrop',
  '.agy-term-copy-backdrop',
  '#plugin-detail-tabpanel',
  'section[aria-label="Accounts"]',
  'section[aria-label="Connections"]',
  '[data-testid="sidebar"]',
  '[data-testid="media-overflow-menu"]'
].join(',');

var MZ_UPSTREAM_LIGHTBOX_TRIGGER_SELECTOR = [
  '.mermaid-wrapper[role="button"]',
  '[data-carousel-media-src]',
  '[aria-label="Open image preview"]',
  '[aria-label="Open Mermaid diagram preview"]',
  '[aria-label="Open video preview"]'
].join(',');

var MZ_INTERACTIVE_ANCESTOR_SELECTOR = [
  'button',
  'a[href]',
  '[role="button"]',
  '[role="tab"]',
  '[role="menuitem"]',
  '[role="option"]',
  '[role="checkbox"]',
  '[role="radio"]',
  '[role="switch"]',
  '[role="combobox"]',
  '[role="toolbar"]',
  '[role="menubar"]',
  'input',
  'select',
  'textarea',
  'label',
  'summary',
  '[contenteditable="true"]',
  'nav',
  'header',
  '[data-window-controls]'
].join(',');

var MZ_CONTENT_SCOPE_SELECTOR = [
  '.prose',
  '[data-markdown-scope]',
  '[data-testid="chat-container"]',
  '[data-testid="notebook-viewer"]',
  '.mermaid',
  '.mermaid-wrapper',
  'figure',
  'article'
].join(',');

var MZ_DECORATIVE_TOKEN_RE = /\b(avatar|icon|icons|lucide|material-symbols|spinner|loader|badge|emoji|favicon|symbol|glyph|checkmark|chevron)\b/i;
var MZ_LOGO_TOKEN_RE = /\b(logo|brand|app-icon|plugin-icon)\b/i;
var MZ_ICON_SRC_RE = /(?:symbols-icons|favicon|\/icons?\/|emoji|avatar)/i;
var MZ_CLICKABLE_CLASS_RE = /\b(cursor-pointer|cursor-zoom-in)\b/;
var MZ_SAFE_MEDIA_SRC_RE = /^(https?:|blob:|data:image\/(png|jpe?g|gif|webp|avif|bmp|svg\+xml)[;,]|\/|\.\.?\/)/i;
var MZ_SVG_DANGEROUS_TAGS = {
  script: 1,
  foreignobject: 1,
  iframe: 1,
  object: 1,
  embed: 1
};
var MZ_SVG_UNSAFE_URI_RE = /^(?:javascript:|vbscript:|data:text\/html|data:application\/xhtml\+xml)/i;

function isSafeMediaSrc(rawSrc) {
  if (typeof rawSrc !== 'string') return false;
  var s = rawSrc.trim();
  if (!s) return false;
  if (/[\x00-\x1f\x7f]/.test(s)) return false;
  if (s.indexOf('//') === 0) return false;
  return MZ_SAFE_MEDIA_SRC_RE.test(s);
}

function mzNormalizeSvgTagName(el) {
  if (!el) return '';
  var raw = String(el.localName || el.tagName || '').toLowerCase();
  var colon = raw.lastIndexOf(':');
  return colon >= 0 ? raw.slice(colon + 1) : raw;
}

function mzSanitizeSvgElementAttrs(el) {
  if (!el || typeof el.removeAttribute !== 'function') return;
  var attrPairs = [];
  if (el.attributes && typeof el.attributes.length === 'number') {
    for (var i = 0; i < el.attributes.length; i++) {
      var item = el.attributes[i];
      if (item && item.name) {
        attrPairs.push([item.name, item.value]);
      }
    }
  } else if (typeof el.getAttributeNames === 'function') {
    var names = el.getAttributeNames();
    for (var j = 0; j < names.length; j++) {
      attrPairs.push([names[j], typeof el.getAttribute === 'function' ? el.getAttribute(names[j]) : '']);
    }
  } else if (el.attributes && typeof el.attributes === 'object') {
    var keys = Object.keys(el.attributes);
    for (var k = 0; k < keys.length; k++) {
      attrPairs.push([keys[k], el.attributes[keys[k]]]);
    }
  }

  for (var a = 0; a < attrPairs.length; a++) {
    var attrName = String(attrPairs[a][0] || '');
    var lowerName = attrName.toLowerCase();
    var attrVal = String(attrPairs[a][1] == null ? '' : attrPairs[a][1]);
    if (lowerName.indexOf('on') === 0 && lowerName.length > 2) {
      try { el.removeAttribute(attrName); } catch (_) {}
      continue;
    }
    if (lowerName === 'href' || lowerName === 'xlink:href' || lowerName === 'src' ||
        lowerName === 'action' || lowerName === 'formaction') {
      var compactVal = attrVal.replace(/[\x00-\x20\x7f]+/g, '');
      if (MZ_SVG_UNSAFE_URI_RE.test(compactVal)) {
        try { el.removeAttribute(attrName); } catch (_) {}
      }
    }
  }
}

function sanitizeSvgSubtree(node) {
  if (!node || node.nodeType !== 1) return;
  mzSanitizeSvgElementAttrs(node);
  var kids = node.childNodes && typeof node.childNodes.length === 'number'
    ? node.childNodes
    : (node.children || []);
  for (var i = kids.length - 1; i >= 0; i--) {
    var child = kids[i];
    if (!child || child.nodeType !== 1) continue;
    var tag = mzNormalizeSvgTagName(child);
    if (MZ_SVG_DANGEROUS_TAGS[tag]) {
      try {
        if (child.parentNode && typeof child.parentNode.removeChild === 'function') {
          child.parentNode.removeChild(child);
        } else if (typeof node.removeChild === 'function') {
          node.removeChild(child);
        }
      } catch (_) {}
      continue;
    }
    // Strip declarative animation elements targeting event handlers or href URIs
    if (tag === 'set' || tag === 'animate' || tag === 'animatetransform') {
      var targetAttr = typeof child.getAttribute === 'function'
        ? String(child.getAttribute('attributeName') || '').trim().toLowerCase()
        : '';
      if (targetAttr.indexOf('on') === 0 || targetAttr === 'href' || targetAttr === 'xlink:href') {
        try {
          if (child.parentNode && typeof child.parentNode.removeChild === 'function') {
            child.parentNode.removeChild(child);
          } else if (typeof node.removeChild === 'function') {
            node.removeChild(child);
          }
        } catch (_) {}
        continue;
      }
    }
    sanitizeSvgSubtree(child);
  }
}

function mzHasReactOnClick(node) {
  if (!node || typeof node !== 'object') return false;
  try {
    var keys = Object.keys(node);
    for (var i = 0; i < keys.length; i++) {
      var k = keys[i];
      if (k.indexOf('__reactProps$') === 0 || k.indexOf('__reactEventHandlers$') === 0) {
        var props = node[k];
        if (props && (typeof props.onClick === 'function' || typeof props.onClickCapture === 'function')) {
          return true;
        }
      }
    }
  } catch (_) {}
  return false;
}

function mzHasInlineClickHandler(el) {
  var cur = el;
  var depth = 0;
  while (cur && cur.nodeType === 1 && depth < 4) {
    if (typeof cur.onclick === 'function') return true;
    if (typeof cur.hasAttribute === 'function' && cur.hasAttribute('onclick')) return true;
    if (MZ_CLICKABLE_CLASS_RE.test(mzGetClassString(cur))) return true;
    if (mzHasReactOnClick(cur)) return true;

    // Stop walking once we reach a broad content container or document body
    var tag = (cur.tagName || '').toLowerCase();
    if (tag === 'body' || tag === 'html' || tag === 'article' || tag === 'main') break;
    if (depth > 0 && cur.matches && (function () {
      try { return cur.matches(MZ_CONTENT_SCOPE_SELECTOR); } catch (_) { return false; }
    })()) {
      break;
    }
    cur = cur.parentElement;
    depth++;
  }
  return false;
}

function mzSafeClosest(el, selector) {
  if (!el || typeof el.closest !== 'function') return null;
  try {
    return el.closest(selector);
  } catch (_) {
    return null;
  }
}

function mzGetClassString(el) {
  if (!el) return '';
  var c = el.className;
  if (typeof c === 'string') return c;
  if (c && typeof c.baseVal === 'string') return c.baseVal;
  if (typeof el.getAttribute === 'function') return el.getAttribute('class') || '';
  return '';
}

function mzGetElementRect(el) {
  if (!el) return { width: 0, height: 0 };
  if (typeof el.getBoundingClientRect === 'function') {
    try {
      var r = el.getBoundingClientRect();
      if (r && Number.isFinite(r.width) && Number.isFinite(r.height)) {
        return { width: r.width, height: r.height };
      }
    } catch (_) {}
  }
  return {
    width: Number(el.offsetWidth || el.clientWidth || 0),
    height: Number(el.offsetHeight || el.clientHeight || 0)
  };
}

function mzIsDecorativeElement(el, rect) {
  if (!el) return true;
  if (typeof el.getAttribute === 'function') {
    if (el.getAttribute('aria-hidden') === 'true') return true;
    var role = (el.getAttribute('role') || '').toLowerCase();
    if (role === 'presentation' || role === 'none' || role === 'img-icon') return true;
    if (el.hasAttribute && el.hasAttribute('data-agy-no-zoom')) return true;
  }

  var cls = mzGetClassString(el);
  var alt = typeof el.getAttribute === 'function' ? (el.getAttribute('alt') || '') : (el.alt || '');
  var testId = typeof el.getAttribute === 'function' ? (el.getAttribute('data-testid') || '') : '';
  var ariaLabel = typeof el.getAttribute === 'function' ? (el.getAttribute('aria-label') || '') : '';
  var combined = cls + ' ' + alt + ' ' + testId + ' ' + ariaLabel;

  if (MZ_DECORATIVE_TOKEN_RE.test(combined)) return true;

  // Exclude small logos / brand icons (<= 96px) while still allowing large logo illustrations.
  if (MZ_LOGO_TOKEN_RE.test(combined) && rect.width <= 96 && rect.height <= 96) {
    return true;
  }

  var tag = (el.tagName || '').toLowerCase();
  if (tag === 'img') {
    var src = el.currentSrc || el.src || (typeof el.getAttribute === 'function' ? (el.getAttribute('src') || '') : '');
    if (!src || !isSafeMediaSrc(src) || MZ_ICON_SRC_RE.test(src)) return true;
    // Broken or unloaded raster images
    if (el.complete === true && typeof el.naturalWidth === 'number' && el.naturalWidth === 0) {
      return true;
    }
  }

  return false;
}

function isInspectableInlineMedia(el) {
  if (!el || !el.tagName) return false;
  var tag = el.tagName.toLowerCase();
  if (tag !== 'img' && tag !== 'svg') return false;

  // Exclude anything inside lightboxes, editors, settings/plugin cards, or video players.
  if (mzSafeClosest(el, MZ_EXCLUDED_CONTAINER_SELECTOR)) return false;

  // Exclude media that already opens upstream media-modal on click.
  if (mzSafeClosest(el, MZ_UPSTREAM_LIGHTBOX_TRIGGER_SELECTOR)) return false;

  // Exclude anything inside interactive UI controls (buttons, links, tabs, menus, headers, nav).
  if (mzSafeClosest(el, MZ_INTERACTIVE_ANCESTOR_SELECTOR)) return false;

  // Exclude elements (or immediate wrappers) that already have their own click/zoom handler
  // (e.g. upstream SUb diff `cursor-zoom-in`, ImageAnswer `cursor-pointer`, inline onclick, React onClick).
  if (mzHasInlineClickHandler(el)) return false;

  // Exclude non-content dialogs (modals/popovers) unless explicitly inside a markdown/prose scope.
  if (mzSafeClosest(el, '[role="dialog"], [role="alertdialog"], [data-bottom-sheet-popup]') &&
      !mzSafeClosest(el, MZ_CONTENT_SCOPE_SELECTOR)) {
    return false;
  }

  var rect = mzGetElementRect(el);
  if (mzIsDecorativeElement(el, rect)) return false;

  if (tag === 'img') {
    if (rect.width <= MZ_MIN_INLINE_IMG_PX || rect.height <= MZ_MIN_INLINE_IMG_PX) {
      return false;
    }
    var natW = Number(el.naturalWidth) || 0;
    var natH = Number(el.naturalHeight) || 0;
    if (natW > 0 && natH > 0 && natW <= MZ_MIN_INLINE_IMG_PX && natH <= MZ_MIN_INLINE_IMG_PX) {
      return false;
    }
    return true;
  }

  // Inline <svg>: require content scope + substantial diagram size so UI/chart chrome isn't hijacked.
  if (tag === 'svg') {
    if (!mzSafeClosest(el, MZ_CONTENT_SCOPE_SELECTOR)) return false;
    if (rect.width < MZ_MIN_INLINE_SVG_W || rect.height < MZ_MIN_INLINE_SVG_H) {
      return false;
    }
    return true;
  }

  return false;
}

function findInspectableInlineTarget(eventTarget) {
  if (!eventTarget) return null;
  var el = eventTarget;
  if (el.nodeType && el.nodeType !== 1) {
    el = el.parentElement || null;
  }
  if (!el || !el.tagName) return null;

  var tag = el.tagName.toLowerCase();
  if (tag === 'img') {
    return isInspectableInlineMedia(el) ? el : null;
  }

  var svg = tag === 'svg' ? el : mzSafeClosest(el, 'svg');
  if (svg && isInspectableInlineMedia(svg)) {
    return svg;
  }
  return null;
}

function serializeSvgToDataUrl(svgEl) {
  if (!svgEl || typeof svgEl.cloneNode !== 'function') return null;
  try {
    var clone = svgEl.cloneNode(true);
    if (!clone) return null;
    sanitizeSvgSubtree(clone);
    var rect = mzGetElementRect(svgEl);
    var w = Math.max(1, Math.round(rect.width || 400));
    var h = Math.max(1, Math.round(rect.height || 300));

    if (typeof clone.getAttribute === 'function' && typeof clone.setAttribute === 'function') {
      if (!clone.getAttribute('xmlns')) {
        clone.setAttribute('xmlns', 'http://www.w3.org/2000/svg');
      }
      var vb = clone.getAttribute('viewBox');
      var targetW = w;
      var targetH = h;
      if (vb) {
        var parts = String(vb).trim().split(/[\s,]+/);
        if (parts.length === 4) {
          var vbW = Number(parts[2]);
          var vbH = Number(parts[3]);
          if (Number.isFinite(vbW) && vbW > 0 && Number.isFinite(vbH) && vbH > 0) {
            targetW = Math.round(vbW);
            targetH = Math.round(vbH);
          }
        }
      } else {
        clone.setAttribute('viewBox', '0 0 ' + w + ' ' + h);
      }
      var attrW = clone.getAttribute('width');
      var attrH = clone.getAttribute('height');
      if (!attrW || /%$/.test(String(attrW).trim())) clone.setAttribute('width', String(targetW));
      if (!attrH || /%$/.test(String(attrH).trim())) clone.setAttribute('height', String(targetH));
    }

    var xml = '';
    if (typeof XMLSerializer === 'function') {
      xml = new XMLSerializer().serializeToString(clone);
    } else if (clone.outerHTML) {
      xml = clone.outerHTML;
    }
    if (!xml) return null;
    return 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(xml);
  } catch (_) {
    return null;
  }
}

function extractInlineMediaInfo(el) {
  if (!el || !el.tagName) return null;
  var tag = el.tagName.toLowerCase();
  if (tag === 'img') {
    var rawSrc = el.currentSrc || el.src || (typeof el.getAttribute === 'function' ? el.getAttribute('src') : '') || '';
    var src = typeof rawSrc === 'string' ? rawSrc.trim() : '';
    if (!isSafeMediaSrc(src)) return null;
    var alt = (typeof el.getAttribute === 'function' ? el.getAttribute('alt') : el.alt) || '';
    var isSvg = /^data:image\/svg\+xml[;,]/i.test(src) || /\.svg(?:$|[?#])/i.test(src);
    var bg = '';
    try {
      if (el.style && el.style.backgroundColor) bg = el.style.backgroundColor;
    } catch (_) {}
    return {
      src: src,
      alt: alt || (isSvg ? 'Diagram preview' : 'Image preview'),
      filename: isSvg ? 'diagram.svg' : 'image.png',
      isSvg: isSvg,
      bg: bg
    };
  }
  if (tag === 'svg') {
    var dataUrl = serializeSvgToDataUrl(el);
    if (!dataUrl) return null;
    var label = (typeof el.getAttribute === 'function' ? (el.getAttribute('aria-label') || el.getAttribute('data-title')) : '') || 'Diagram preview';
    return {
      src: dataUrl,
      alt: label,
      filename: 'diagram.svg',
      isSvg: true,
      bg: ''
    };
  }
  return null;
}
