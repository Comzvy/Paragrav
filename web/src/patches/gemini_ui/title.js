/**
 * patches/gemini_ui/title.js - Display-side auto-title truncation & workspace-echo
 * guard for conversation headers (covers Direct Google OAuth unproxied requests
 * and historical conversations whose auto-generated titles exceed the header budget).
 *
 * Manual user renames (`annotations.title`) are never altered by this helper.
 * ES5-compatible to match sibling gemini_ui fragments.
 */
'use strict';

var AGY_MAX_AUTO_TITLE_CHARS = 28;

var AGY_TITLE_WEAK_WORDS = {
  'and': 1, 'or': 1, 'for': 1, 'the': 1, 'a': 1, 'an': 1,
  'of': 1, 'in': 1, 'on': 1, 'to': 1, 'with': 1, 'by': 1,
  'at': 1, 'from': 1, 'dan': 1, 'atau': 1, 'untuk': 1,
  'di': 1, 'ke': 1, 'dari': 1, 'yang': 1, 'dengan': 1,
  '&': 1, '-': 1, '/': 1, ':': 1, '+': 1, 'vs': 1
};

var AGY_TITLE_LABEL_PREFIXES = [
  'conversation title:', 'conversation title\uff1a',
  'title:', 'title\uff1a',
  'judul:', 'judul\uff1a',
  'topic:', 'topic\uff1a',
  'topik:', 'topik\uff1a',
  'summary:', 'summary\uff1a',
  'ringkasan:', 'ringkasan\uff1a',
  'subject:', 'subject\uff1a',
  'subjek:', 'subjek\uff1a'
];

var AGY_TITLE_FILLER_PREFIXES = [
  ['please'],
  ['help', 'me'],
  ['tolong'],
  ['bantu']
];

function agyTitleCodePointLen(str) {
  var s = String(str || '');
  if (typeof Array.from === 'function') {
    return Array.from(s).length;
  }
  var count = 0;
  for (var i = 0; i < s.length; i++) {
    var code = s.charCodeAt(i);
    if (code >= 0xD800 && code <= 0xDBFF && i + 1 < s.length) {
      var next = s.charCodeAt(i + 1);
      if (next >= 0xDC00 && next <= 0xDFFF) {
        i++;
      }
    }
    count++;
  }
  return count;
}

function agyTitleSliceCodePoints(str, maxChars) {
  var s = String(str || '');
  var out = '';
  var count = 0;
  for (var i = 0; i < s.length && count < maxChars; i++) {
    var code = s.charCodeAt(i);
    if (code >= 0xD800 && code <= 0xDBFF && i + 1 < s.length) {
      var next = s.charCodeAt(i + 1);
      if (next >= 0xDC00 && next <= 0xDFFF) {
        out += s.charAt(i) + s.charAt(i + 1);
        i++;
        count++;
        continue;
      }
    }
    out += s.charAt(i);
    count++;
  }
  return out;
}

function agyTitleCollapseWhitespace(str) {
  return String(str || '').trim().replace(/\s+/g, ' ');
}

function agyTitleStripTrailingPunct(str) {
  var s = String(str || '').trim();
  var last = s.length;
  while (last > 0) {
    var ch = s.charAt(last - 1);
    if (/\s/.test(ch) || /[.,:;!?\-\u2013\u2014\u2026\/&"'`]/.test(ch) ||
        ch === '\u201C' || ch === '\u201D' || ch === '\u2018' || ch === '\u2019') {
      last--;
    } else {
      break;
    }
  }
  return s.slice(0, last).trim();
}

function agyTitleExtractWorkspaceUri(raw) {
  if (typeof raw !== 'string') return '';
  var s = raw.trim();
  if (!s) return '';
  if (s.indexOf('://') !== -1 || s.indexOf('/') !== -1 || s.indexOf('\\') !== -1) {
    var clean = s.split('?')[0].split('#')[0].replace(/[\\\/]+$/, '');
    if (!clean) return '';
    var segs = clean.split(/[\\\/]+/);
    var base = segs.length > 0 ? segs[segs.length - 1] : '';
    try {
      return decodeURIComponent(base).trim();
    } catch (_) {
      return base.trim();
    }
  }
  return s;
}

function agyTitleStripLabelPrefix(str) {
  var cur = String(str || '').trim();
  for (var pass = 0; pass < 2; pass++) {
    var low = cur.toLowerCase();
    var matched = false;
    for (var i = 0; i < AGY_TITLE_LABEL_PREFIXES.length; i++) {
      var pref = AGY_TITLE_LABEL_PREFIXES[i];
      if (low.indexOf(pref) === 0) {
        cur = cur.slice(pref.length).trim();
        matched = true;
        break;
      }
    }
    if (!matched) break;
  }
  return cur;
}

function agyTitleStripSymmetricUnderscoreToken(str) {
  var words = String(str || '').trim().split(/\s+/);
  var out = [];
  for (var i = 0; i < words.length; i++) {
    var w = words[i];
    if (!w) continue;
    if (w.length >= 3 && w.charAt(0) === '_' && w.charAt(w.length - 1) === '_') {
      var inner = w.slice(1, -1);
      if (inner.indexOf('_') === -1) {
        w = inner;
      }
    }
    out.push(w);
  }
  return out.join(' ');
}

function agyTitleStripMarkdownAndQuotes(input) {
  var s = String(input || '').trim();
  for (var pass = 0; pass < 4; pass++) {
    var prev = s;
    s = s.replace(/^#+/, '').trim();
    var bullets = ['- ', '* ', '\u2022 ', '\u00b7 ', '\u2013 ', '\u2014 '];
    for (var b = 0; b < bullets.length; b++) {
      if (s.indexOf(bullets[b]) === 0) {
        s = s.slice(bullets[b].length).trim();
        break;
      }
    }
    s = agyTitleStripLabelPrefix(s).trim();
    s = s.replace(/\*\*/g, '').replace(/~~/g, '').replace(/`/g, '').replace(/^\*+|\*+$/g, '');
    s = agyTitleStripSymmetricUnderscoreToken(s);
    s = s.replace(/^[\u0022\u0027\u201C\u201D\u2018\u2019`]+|[\u0022\u0027\u201C\u201D\u2018\u2019`]+$/g, '').trim();
    s = agyTitleCollapseWhitespace(s);
    if (s === prev) break;
  }
  return s;
}

function agyTitleCleanWordEdge(w) {
  return String(w || '').replace(/^[\u0022\u0027()\[\]{}.,:;!?]+|[\u0022\u0027()\[\]{}.,:;!?]+$/g, '').toLowerCase();
}

function agyTitleTrimWeakEdges(input) {
  var words = String(input || '').trim().split(/\s+/);
  var filtered = [];
  for (var i = 0; i < words.length; i++) {
    if (words[i]) filtered.push(words[i]);
  }
  while (filtered.length > 1) {
    var last = agyTitleCleanWordEdge(filtered[filtered.length - 1]);
    if (AGY_TITLE_WEAK_WORDS[last]) {
      filtered.pop();
    } else {
      break;
    }
  }
  while (filtered.length > 1) {
    var first = agyTitleCleanWordEdge(filtered[0]);
    if (AGY_TITLE_WEAK_WORDS[first]) {
      filtered.shift();
    } else {
      break;
    }
  }
  return agyTitleCollapseWhitespace(filtered.join(' '));
}

function agyTitleStripRedundantWorkspace(title, workspaceName) {
  var hint = agyTitleExtractWorkspaceUri(workspaceName);
  if (hint.length < 3) return title;
  var words = title.trim().split(/\s+/);
  var nonEmpty = [];
  for (var i = 0; i < words.length; i++) {
    if (words[i]) nonEmpty.push(words[i]);
  }
  if (nonEmpty.length < 2) return title;
  var lowHint = hint.toLowerCase();
  var kept = [];
  var removed = false;
  for (var j = 0; j < nonEmpty.length; j++) {
    var clean = nonEmpty[j].replace(/^[\u0022\u0027()\[\]{}.,:;!?\-\u2013\u2014\/\\]+|[\u0022\u0027()\[\]{}.,:;!?\-\u2013\u2014\/\\]+$/g, '').toLowerCase();
    if (clean === lowHint) {
      removed = true;
    } else {
      kept.push(nonEmpty[j]);
    }
  }
  if (!removed || kept.length === 0) return title;
  if (kept.length === 1 && agyTitleCodePointLen(agyTitleStripTrailingPunct(kept[0])) < 3) {
    return title;
  }
  var next = agyTitleCollapseWhitespace(kept.join(' '));
  return agyTitleTrimWeakEdges(next);
}

function agyTitleStripLeadingFillerPrefixes(title) {
  var cur = title;
  for (var pass = 0; pass < 2; pass++) {
    var words = cur.trim().split(/\s+/);
    var nonEmpty = [];
    for (var i = 0; i < words.length; i++) {
      if (words[i]) nonEmpty.push(words[i]);
    }
    if (nonEmpty.length < 2) break;
    var matched = false;
    for (var p = 0; p < AGY_TITLE_FILLER_PREFIXES.length; p++) {
      var prefWords = AGY_TITLE_FILLER_PREFIXES[p];
      if (nonEmpty.length - prefWords.length < 2) continue;
      var ok = true;
      for (var k = 0; k < prefWords.length; k++) {
        if (agyTitleCleanWordEdge(nonEmpty[k]) !== prefWords[k]) {
          ok = false;
          break;
        }
      }
      if (ok) {
        cur = agyTitleCollapseWhitespace(nonEmpty.slice(prefWords.length).join(' '));
        matched = true;
        break;
      }
    }
    if (!matched) break;
  }
  return cur;
}

function agyTitleClampToMaxChars(str, maxChars) {
  if (agyTitleCodePointLen(str) <= maxChars) {
    return agyTitleStripTrailingPunct(str);
  }
  var words = String(str || '').trim().split(/\s+/);
  var kept = [];
  var total = 0;
  for (var i = 0; i < words.length; i++) {
    var w = words[i];
    if (!w) continue;
    var wLen = agyTitleCodePointLen(w);
    var add = kept.length === 0 ? wLen : (wLen + 1);
    if (total + add > maxChars) break;
    kept.push(w);
    total += add;
  }
  if (kept.length === 0) {
    for (var j = 0; j < words.length; j++) {
      if (words[j]) {
        return agyTitleStripTrailingPunct(agyTitleSliceCodePoints(words[j], maxChars));
      }
    }
    return '';
  }
  var clamped = agyTitleTrimWeakEdges(kept.join(' '));
  clamped = agyTitleStripTrailingPunct(clamped);
  if (!clamped) clamped = agyTitleStripTrailingPunct(kept[0]);
  return clamped;
}

function shortenAutoConversationTitle(rawTitle, workspaceName, maxChars) {
  if (typeof rawTitle !== 'string' || !rawTitle) return '';
  var limit = (typeof maxChars === 'number' && maxChars > 0) ? maxChars : AGY_MAX_AUTO_TITLE_CHARS;
  var normalized = rawTitle.replace(/\r\n/g, '\n').replace(/\r/g, '\n');
  var lines = normalized.split('\n');
  var line = '';
  for (var i = 0; i < lines.length; i++) {
    var trimmed = lines[i].trim();
    if (!trimmed) continue;
    if (trimmed.toLowerCase().indexOf('```') === 0) continue;
    line = trimmed;
    break;
  }
  if (!line) return '';
  var fenceIdx = line.indexOf('```');
  if (fenceIdx > 0) {
    line = line.slice(0, fenceIdx).trim();
  }
  var cleaned = agyTitleStripMarkdownAndQuotes(line);
  if (!cleaned) return '';
  cleaned = agyTitleStripRedundantWorkspace(cleaned, workspaceName);
  cleaned = agyTitleStripLeadingFillerPrefixes(cleaned);
  cleaned = agyTitleCollapseWhitespace(cleaned);
  cleaned = agyTitleStripTrailingPunct(cleaned);
  if (!cleaned) {
    return agyTitleClampToMaxChars(agyTitleCollapseWhitespace(line), limit);
  }
  return agyTitleClampToMaxChars(cleaned, limit);
}

if (typeof window !== 'undefined') {
  window.__agShortenAutoTitle = shortenAutoConversationTitle;
  window.__agExtractTitleWorkspaceName = agyTitleExtractWorkspaceUri;
}
