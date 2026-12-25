(function (global) {
  'use strict';

  function escapeHtml(text) {
    return String(text == null ? '' : text)
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }

  function safeUrl(raw) {
    var s = String(raw || '').trim();
    if (/^https?:\/\//i.test(s) || /^mailto:/i.test(s)) return s;
    return '';
  }

  function renderInline(escaped) {
    var s = escaped;
    s = s.replace(/`([^`]+)`/g, '<code>$1</code>');
    s = s.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
    s = s.replace(/\*([^*]+)\*/g, '<em>$1</em>');
    s = s.replace(/\[([^\]]+)\]\(([^)\s]+)\)/g, function (_, label, url) {
      var ok = safeUrl(url);
      if (!ok) return label;
      return '<a href="' + escapeHtml(ok) + '" target="_blank" rel="noopener noreferrer">' + label + '</a>';
    });
    return s;
  }

  function renderDiffBlock(lines) {
    var out = [];
    for (var i = 0; i < lines.length; i++) {
      var ln = lines[i];
      var cls = 'oc-diff-line';
      if (ln.indexOf('@@') === 0) cls += ' oc-diff-hunk';
      else if (ln.indexOf('+') === 0) cls += ' oc-diff-add';
      else if (ln.indexOf('-') === 0) cls += ' oc-diff-del';
      out.push('<div class="' + cls + '">' + escapeHtml(ln || ' ') + '</div>');
    }
    return out.join('');
  }

  function renderMarkdown(text) {
    var src = String(text == null ? '' : text).replace(/\r\n/g, '\n');
    var parts = [];
    var fenceRe = /```([a-zA-Z0-9_+-]*)\n([\s\S]*?)```/g;
    var last = 0;
    var m;
    while ((m = fenceRe.exec(src)) !== null) {
      if (m.index > last) parts.push({ type: 'md', text: src.slice(last, m.index) });
      parts.push({ type: 'code', lang: m[1] || '', text: m[2] });
      last = m.index + m[0].length;
    }
    if (last < src.length) parts.push({ type: 'md', text: src.slice(last) });
    if (parts.length === 0) parts.push({ type: 'md', text: src });

    var html = [];
    for (var p = 0; p < parts.length; p++) {
      var part = parts[p];
      if (part.type === 'code') {
        if (part.lang === 'diff' || part.lang === 'patch') {
          html.push('<pre>' + renderDiffBlock(part.text.split('\n')) + '</pre>');
        } else {
          html.push('<pre><code class="lang-' + escapeHtml(part.lang) + '">' + escapeHtml(part.text) + '</code></pre>');
        }
        continue;
      }
      var lines = part.text.split('\n');
      var inUl = false, inOl = false, inQuote = false, inTable = false;
      var para = [];
      function flushPara() {
        if (para.length) {
          html.push('<p>' + para.map(function (l) { return renderInline(escapeHtml(l)); }).join('<br>') + '</p>');
          para = [];
        }
      }
      function flushLists() {
        if (inUl) { html.push('</ul>'); inUl = false; }
        if (inOl) { html.push('</ol>'); inOl = false; }
        if (inQuote) { html.push('</blockquote>'); inQuote = false; }
        if (inTable) { html.push('</tbody></table>'); inTable = false; }
      }
      for (var i = 0; i < lines.length; i++) {
        var line = lines[i];
        var trimmed = line.trim();
        if (!trimmed) {
          flushPara();
          if (inUl) { html.push('</ul>'); inUl = false; }
          if (inOl) { html.push('</ol>'); inOl = false; }
          if (inQuote) { html.push('</blockquote>'); inQuote = false; }
          continue;
        }
        var h = /^(#{1,4})\s+(.*)$/.exec(trimmed);
        if (h) {
          flushPara(); flushLists();
          var lvl = h[1].length;
          html.push('<h' + lvl + '>' + renderInline(escapeHtml(h[2])) + '</h' + lvl + '>');
          continue;
        }
        if (trimmed.indexOf('> ') === 0) {
          flushPara();
          if (!inQuote) { flushLists(); html.push('<blockquote>'); inQuote = true; }
          html.push(renderInline(escapeHtml(trimmed.slice(2))) + '<br>');
          continue;
        }
        if (/^[-*+]\s+/.test(trimmed)) {
          flushPara();
          if (inOl) { html.push('</ol>'); inOl = false; }
          if (inQuote) { html.push('</blockquote>'); inQuote = false; }
          if (!inUl) { html.push('<ul>'); inUl = true; }
          html.push('<li>' + renderInline(escapeHtml(trimmed.replace(/^[-*+]\s+/, ''))) + '</li>');
          continue;
        }
        if (/^\d+\.\s+/.test(trimmed)) {
          flushPara();
          if (inUl) { html.push('</ul>'); inUl = false; }
          if (inQuote) { html.push('</blockquote>'); inQuote = false; }
          if (!inOl) { html.push('<ol>'); inOl = true; }
          html.push('<li>' + renderInline(escapeHtml(trimmed.replace(/^\d+\.\s+/, ''))) + '</li>');
          continue;
        }
        if (trimmed.indexOf('|') === 0 && trimmed.lastIndexOf('|') > 0) {
          flushPara();
          if (!inTable) {
            var cells = trimmed.slice(1, -1).split('|').map(function (c) { return renderInline(escapeHtml(c.trim())); });
            html.push('<table><thead><tr>' + cells.map(function (c) { return '<th>' + c + '</th>'; }).join('') + '</tr></thead><tbody>');
            inTable = true;
            if (i + 1 < lines.length && /^\|?[\s:-|]+\|?$/.test(lines[i + 1].trim())) i++;
          } else if (!/^\|?[\s:-|]+\|?$/.test(trimmed)) {
            var tds = trimmed.slice(1, -1).split('|').map(function (c) { return renderInline(escapeHtml(c.trim())); });
            html.push('<tr>' + tds.map(function (c) { return '<td>' + c + '</td>'; }).join('') + '</tr>');
          }
          continue;
        }
        if (inTable) { html.push('</tbody></table>'); inTable = false; }
        para.push(line);
      }
      flushPara(); flushLists();
    }
    return html.join('');
  }

  global.OCMarkdown = { render: renderMarkdown, escapeHtml: escapeHtml, safeUrl: safeUrl };
})(window);
