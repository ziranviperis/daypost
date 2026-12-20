(function () {
  'use strict';

  var editors = Array.prototype.slice.call(document.querySelectorAll('.editor[data-field]'));
  if (!editors.length) return;

  // 编辑器命令的统一收口：现在走 document.execCommand（已废弃但各浏览器仍稳定支持）。
  // 将来若要换成自研 Selection API 或第三方编辑器，只改这个函数即可。
  function runCommand(cmd, value) {
    try {
      return document.execCommand(cmd, false, value === undefined ? null : value);
    } catch (e) {
      return false;
    }
  }

  runCommand('defaultParagraphSeparator', 'p');

  var bodies = editors.map(function (ed) { return ed.querySelector('.editor-body'); }).filter(Boolean);
  var activeBody = null;

  function findBody(node) {
    for (var i = 0; i < bodies.length; i++) {
      if (bodies[i].contains(node)) return bodies[i];
    }
    return null;
  }

  function grow(el) {
    el.style.height = 'auto';
    var max = 520;
    el.style.height = Math.min(el.scrollHeight, max) + 'px';
  }
  bodies.forEach(function (body) {
    body.addEventListener('focus', function () { activeBody = body; });
    body.addEventListener('input', function () { grow(body); });
    grow(body);
  });

  function placeCaretAtEnd(el) {
    el.focus();
    var range = document.createRange();
    range.selectNodeContents(el);
    range.collapse(false);
    var sel = window.getSelection();
    sel.removeAllRanges();
    sel.addRange(range);
  }

  // ---------- 图片：上传并插入 ----------
  var picker = document.createElement('input');
  picker.type = 'file';
  picker.accept = 'image/*';
  picker.style.display = 'none';
  document.body.appendChild(picker);
  var pickerTarget = null;

  function uploadImage(file, body) {
    if (!file || !/^image\//.test(file.type)) return;
    var data = new FormData();
    data.append('file', file);
    fetch('/upload', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'X-Requested-With': 'daypost' },
      body: data
    }).then(function (res) {
      if (!res.ok) throw new Error('upload failed: ' + res.status);
      return res.json();
    }).then(function (payload) {
      insertImage(body, payload.url, payload.name || file.name);
    }).catch(function () {
      window.alert('图片上传失败，请重试');
    });
  }

  function insertImage(body, url, alt) {
    body.focus();
    var sel = window.getSelection();
    if (!sel || !sel.rangeCount || !body.contains(sel.anchorNode)) placeCaretAtEnd(body);
    var safeAlt = String(alt || '图片').replace(/"/g, '&quot;');
    runCommand('insertHTML',
      '<p><img src="' + url + '" alt="' + safeAlt + '"></p><p><br></p>');
    grow(body);
    scheduleDraft();
  }

  picker.addEventListener('change', function () {
    var file = picker.files && picker.files[0];
    if (file && pickerTarget) uploadImage(file, pickerTarget);
    picker.value = '';
  });

  // ---------- 选中文本：浮出格式工具条 ----------
  var selBar = document.createElement('div');
  selBar.className = 'sel-toolbar';
  selBar.hidden = true;
  selBar.setAttribute('role', 'toolbar');
  selBar.setAttribute('aria-label', '文本格式');
  selBar.innerHTML =
    '<button type="button" data-cmd="bold" title="加粗" aria-label="加粗"><b>B</b></button>' +
    '<button type="button" data-cmd="italic" title="斜体" aria-label="斜体"><i>I</i></button>' +
    '<button type="button" data-cmd="strikeThrough" title="删除线" aria-label="删除线"><span class="strike">S</span></button>' +
    '<button type="button" data-act="link" title="链接" aria-label="链接">链接</button>';
  document.body.appendChild(selBar);

  var barBody = null;

  function clearImgSelection() {
    Array.prototype.forEach.call(document.querySelectorAll('.editor-body img.is-selected'), function (img) {
      img.classList.remove('is-selected');
    });
  }

  function imageOnlySelection(range) {
    var frag = range.cloneContents();
    var imgs = Array.prototype.slice.call(frag.querySelectorAll('img'));
    if (!imgs.length) return false;
    return (frag.textContent || '').replace(/[\s\u00a0]/g, '') === '';
  }

  function hideBar() {
    selBar.hidden = true;
    barBody = null;
  }

  function updateBar() {
    var sel = window.getSelection();
    if (!sel || !sel.rangeCount) { hideBar(); return; }
    var range = sel.getRangeAt(0);
    if (range.collapsed) { hideBar(); return; }
    var body = findBody(range.commonAncestorContainer);
    if (!body) { hideBar(); clearImgSelection(); return; }
    if (imageOnlySelection(range)) { hideBar(); return; }

    barBody = body;
    selBar.hidden = false;
    var barW = selBar.offsetWidth || 150;
    var rect = range.getBoundingClientRect();
    var left = rect.left + rect.width / 2 - barW / 2;
    left = Math.max(8, Math.min(left, window.innerWidth - barW - 8));
    var top = rect.top - selBar.offsetHeight - 8;
    if (top < 8) top = rect.bottom + 8;
    selBar.style.left = left + 'px';
    selBar.style.top = top + 'px';
  }

  var selTimer = null;
  document.addEventListener('selectionchange', function () {
    clearTimeout(selTimer);
    selTimer = setTimeout(updateBar, 20);
  });

  selBar.addEventListener('mousedown', function (e) { e.preventDefault(); });
  selBar.addEventListener('click', function (e) {
    var btn = e.target.closest ? e.target.closest('button') : null;
    if (!btn) return;
    var body = barBody || activeBody;
    if (!body) return;
    if (btn.dataset.cmd) {
      runCommand(btn.dataset.cmd, null);
    } else if (btn.dataset.act === 'link') {
      var url = window.prompt('链接地址', 'https://');
      if (url) runCommand('createLink', url);
    }
    if (body) grow(body);
    scheduleDraft();
    updateBar();
  });

  // ---------- 右键：插入菜单 ----------
  var ctx = document.createElement('div');
  ctx.className = 'ctx-menu';
  ctx.hidden = true;
  ctx.setAttribute('role', 'menu');
  ctx.innerHTML =
    '<button class="ctx-item" type="button" data-insert="image">' +
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="16" rx="2.5"/><circle cx="8.5" cy="9.5" r="1.6"/><path d="M21 15.5 16 10 5.5 20"/></svg>' +
    '插入图片</button>' +
    '<button class="ctx-item" type="button" data-insert="ul">' +
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M9 6h12M9 12h12M9 18h12"/><circle cx="4.5" cy="6" r="1.3" fill="currentColor" stroke="none"/><circle cx="4.5" cy="12" r="1.3" fill="currentColor" stroke="none"/><circle cx="4.5" cy="18" r="1.3" fill="currentColor" stroke="none"/></svg>' +
    '无序列表</button>' +
    '<button class="ctx-item" type="button" data-insert="ol">' +
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M10 6h11M10 12h11M10 18h11"/><path d="M3.6 5.2 4.8 4.5V8M3.4 11.4c.4-.6 1-.9 1.6-.6.7.3.8 1.1.2 1.7L3.4 15h2.4" stroke-width="1.4"/><path d="M3.5 16.8h2.2l-1.3 1.8h.4c.6 0 1 .5 1 1.1s-.5 1.1-1.1 1.1c-.5 0-1-.3-1.1-.7" stroke-width="1.4"/></svg>' +
    '有序列表</button>' +
    '<button class="ctx-item" type="button" data-insert="quote">' +
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M9 7H5v4h4v4H5M19 7h-4v4h4v4h-4"/></svg>' +
    '引用</button>' +
    '<button class="ctx-item" type="button" data-insert="code">' +
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="m9 8-4 4 4 4M15 8l4 4-4 4"/></svg>' +
    '代码块</button>';
  document.body.appendChild(ctx);

  var ctxBody = null;

  function hideCtx() { ctx.hidden = true; }

  function showCtx(x, y) {
    ctx.hidden = false;
    var w = ctx.offsetWidth || 150;
    var h = ctx.offsetHeight || 190;
    ctx.style.left = Math.max(8, Math.min(x, window.innerWidth - w - 8)) + 'px';
    ctx.style.top = Math.max(8, Math.min(y, window.innerHeight - h - 8)) + 'px';
  }

  bodies.forEach(function (body) {
    body.addEventListener('contextmenu', function (e) {
      e.preventDefault();
      ctxBody = body;
      activeBody = body;

      // 把光标放到右键点击处
      var range = null;
      if (document.caretRangeFromPoint) {
        range = document.caretRangeFromPoint(e.clientX, e.clientY);
      } else if (document.caretPositionFromPoint) {
        var pos = document.caretPositionFromPoint(e.clientX, e.clientY);
        if (pos) {
          range = document.createRange();
          range.setStart(pos.offsetNode, pos.offset);
          range.collapse(true);
        }
      }
      if (range && body.contains(range.startContainer)) {
        var sel = window.getSelection();
        sel.removeAllRanges();
        sel.addRange(range);
      } else {
        placeCaretAtEnd(body);
      }

      hideBar();
      clearImgSelection();
      showCtx(e.clientX, e.clientY);
    });
  });

  ctx.addEventListener('mousedown', function (e) { e.preventDefault(); });
  ctx.addEventListener('click', function (e) {
    var item = e.target.closest ? e.target.closest('.ctx-item') : null;
    if (!item || !ctxBody) return;
    var kind = item.dataset.insert;
    hideCtx();
    ctxBody.focus();

    if (kind === 'image') {
      pickerTarget = ctxBody;
      picker.click();
      return;
    }
    if (kind === 'ul') runCommand('insertUnorderedList', null);
    if (kind === 'ol') runCommand('insertOrderedList', null);
    if (kind === 'quote') runCommand('formatBlock', 'blockquote');
    if (kind === 'code') runCommand('insertHTML', '<pre><code><br></code></pre>');
    grow(ctxBody);
    scheduleDraft();
  });

  document.addEventListener('click', function (e) {
    if (!ctx.hidden && !ctx.contains(e.target)) hideCtx();
  });
  document.addEventListener('keydown', function (e) {
    if (e.key === 'Escape') { hideCtx(); hideBar(); }
  });
  window.addEventListener('scroll', hideCtx, true);
  window.addEventListener('resize', hideCtx);

  // ---------- 图片：点击选中、退格删除 ----------
  function nearestBlock(node, body) {
    var cur = node;
    while (cur && cur !== body) {
      if (cur.nodeType === 1 && /^(P|DIV|LI|BLOCKQUOTE|PRE|H[1-3]|UL|OL)$/.test(cur.tagName)) return cur;
      cur = cur.parentNode;
    }
    return body;
  }

  function siblingBeforeBlock(node, body) {
    var block = nearestBlock(node, body);
    if (block === body) return null;
    var prev = block.previousElementSibling;
    while (prev) {
      if (prev.tagName === 'IMG') return prev;
      var text = (prev.textContent || '').replace(/[\s\u00a0]/g, '');
      if (text !== '') return null;
      var imgs = prev.querySelectorAll('img');
      if (imgs.length) return imgs[imgs.length - 1];
      prev = prev.previousElementSibling;
    }
    return null;
  }

  function imageBeforeCaret(range, body) {
    var node = range.startContainer;
    var offset = range.startOffset;
    if (node.nodeType === 3) {
      if (offset > 0) return null;
      var sib = node.previousSibling;
      while (sib && sib.nodeType === 3 && sib.nodeValue === '') sib = sib.previousSibling;
      if (sib && sib.nodeType === 1) {
        if (sib.tagName === 'IMG') return sib;
        var text = (sib.textContent || '').replace(/[\s\u00a0]/g, '');
        if (text === '') {
          var imgs = sib.querySelectorAll('img');
          if (imgs.length) return imgs[imgs.length - 1];
        }
      }
      return siblingBeforeBlock(node, body);
    }
    if (offset > 0) {
      var child = node.childNodes[offset - 1];
      if (child.nodeType === 3) return null;
      if (child.nodeType === 1) {
        if (child.tagName === 'IMG') return child;
        var t = (child.textContent || '').replace(/[\s\u00a0]/g, '');
        if (t === '') {
          var inChild = child.querySelectorAll('img');
          if (inChild.length) return inChild[inChild.length - 1];
        }
        return null;
      }
      return null;
    }
    return siblingBeforeBlock(node, body);
  }

  function imageAfterCaret(range, body) {
    var node = range.startContainer;
    var offset = range.startOffset;
    if (node.nodeType === 3) {
      if (offset < node.nodeValue.length) return null;
      var sib = node.nextSibling;
      while (sib && sib.nodeType === 3 && sib.nodeValue === '') sib = sib.nextSibling;
      if (sib && sib.nodeType === 1) {
        if (sib.tagName === 'IMG') return sib;
        var text = (sib.textContent || '').replace(/[\s\u00a0]/g, '');
        if (text === '') {
          var imgs = sib.querySelectorAll('img');
          if (imgs.length) return imgs[0];
        }
      }
      return null;
    }
    if (offset < node.childNodes.length) {
      var child = node.childNodes[offset];
      if (child.nodeType === 3) return null;
      if (child.nodeType === 1) {
        if (child.tagName === 'IMG') return child;
        var t = (child.textContent || '').replace(/[\s\u00a0]/g, '');
        if (t === '') {
          var inChild = child.querySelectorAll('img');
          if (inChild.length) return inChild[0];
        }
      }
      return null;
    }
    var block = nearestBlock(node, body);
    var next = block.nextElementSibling;
    while (next) {
      if (next.tagName === 'IMG') return next;
      var nt = (next.textContent || '').replace(/[\s\u00a0]/g, '');
      if (nt === '') {
        var nim = next.querySelectorAll('img');
        if (nim.length) return nim[0];
        next = next.nextElementSibling;
        continue;
      }
      return null;
    }
    return null;
  }

  function removeImage(img) {
    var body = findBody(img);
    if (!body) return;
    var block = img.parentNode;
    var onlyImg = block && block !== body &&
      (block.textContent || '').replace(/[\s\u00a0]/g, '') === '' &&
      block.querySelectorAll('img').length === 1;

    var next = null, prev = null;
    if (onlyImg) {
      next = block.nextElementSibling;
      prev = block.previousElementSibling;
      block.parentNode.removeChild(block);
    } else {
      img.parentNode.removeChild(img);
    }

    clearImgSelection();
    body.focus();
    var target = next || prev;
    if (target) {
      var r = document.createRange();
      if (next) {
        r.setStart(target, 0);
      } else {
        r.selectNodeContents(target);
        r.collapse(false);
      }
      var s = window.getSelection();
      s.removeAllRanges();
      s.addRange(r);
    } else {
      placeCaretAtEnd(body);
    }
    grow(body);
  }

  bodies.forEach(function (body) {
    body.addEventListener('click', function (e) {
      var img = e.target && e.target.tagName === 'IMG' ? e.target : null;
      if (img && body.contains(img)) {
        e.preventDefault();
        clearImgSelection();
        img.classList.add('is-selected');
        var range = document.createRange();
        range.selectNode(img);
        var sel = window.getSelection();
        sel.removeAllRanges();
        sel.addRange(range);
        hideBar();
      } else if (!e.target || e.target.tagName !== 'IMG') {
        clearImgSelection();
      }
    });

    body.addEventListener('keydown', function (e) {
      if (e.key !== 'Backspace' && e.key !== 'Delete') return;
      var sel = window.getSelection();
      if (!sel || !sel.rangeCount) return;
      var range = sel.getRangeAt(0);

      // 1) 选中的内容只有图片（点击图片或拖选）
      if (!range.collapsed) {
        if (imageOnlySelection(range)) {
          e.preventDefault();
          var frag = range.cloneContents();
          var imgs = Array.prototype.slice.call(frag.querySelectorAll('img'));
          imgs.forEach(function (img) {
            // 找到正文里对应的那张图再删
            var all = body.querySelectorAll('img');
            for (var i = 0; i < all.length; i++) {
              if (all[i].getAttribute('src') === img.getAttribute('src')) {
                removeImage(all[i]);
                break;
              }
            }
          });
        }
        return;
      }

      // 2) 折叠光标：紧邻前后有图片
      if (e.key === 'Backspace') {
        var prev = imageBeforeCaret(range, body);
        if (prev) { e.preventDefault(); removeImage(prev); }
      } else {
        var next = imageAfterCaret(range, body);
        if (next) { e.preventDefault(); removeImage(next); }
      }
    });
  });

  // ---------- 粘贴：图片上传；其他纯文本 ----------
  bodies.forEach(function (body) {
    body.addEventListener('paste', function (e) {
      var items = Array.prototype.slice.call((e.clipboardData && e.clipboardData.items) || []);
      var img = items.filter(function (i) { return i.type.indexOf('image/') === 0; })[0];
      if (img) {
        e.preventDefault();
        activeBody = body;
        uploadImage(img.getAsFile(), body);
        return;
      }
      e.preventDefault();
      var text = (e.clipboardData || window.clipboardData).getData('text/plain');
      runCommand('insertText', text);
      grow(body);
      scheduleDraft();
    });

    ['dragover', 'drop'].forEach(function (evt) {
      body.addEventListener(evt, function (e) {
        e.preventDefault();
        if (evt === 'drop') {
          var file = e.dataTransfer.files && e.dataTransfer.files[0];
          if (file && /^image\//.test(file.type)) uploadImage(file, body);
        }
      });
    });
  });

  // ---------- 提交前：DOM → Markdown ----------
  // elementMarkdown 负责给「这个元素自己」套上标记（加粗/斜体/链接…）；
  // inlineMarkdown 则串起一个节点的所有子节点。
  function elementMarkdown(el) {
    var tag = el.tagName.toLowerCase();
    var inner = inlineMarkdown(el);
    if (tag === 'strong' || tag === 'b') return '**' + inner + '**';
    if (tag === 'em' || tag === 'i') return '*' + inner + '*';
    if (tag === 's' || tag === 'strike' || tag === 'del') return '~~' + inner + '~~';
    if (tag === 'code') return '`' + inner + '`';
    if (tag === 'a') return '[' + inner + '](' + el.getAttribute('href') + ')';
    if (tag === 'img') return '![' + (el.getAttribute('alt') || '') + '](' + el.getAttribute('src') + ')';
    if (tag === 'br') return '\n';
    return inner;
  }

  function inlineMarkdown(node) {
    var s = '';
    Array.prototype.forEach.call(node.childNodes, function (child) {
      if (child.nodeType === 3) { s += child.nodeValue.replace(/\s+/g, ' '); return; }
      if (child.nodeType !== 1) return;
      s += elementMarkdown(child);
    });
    return s;
  }

  function toMarkdown(root) {
    var out = [];
    var inlineTags = { b: 1, strong: 1, i: 1, em: 1, s: 1, strike: 1, del: 1, code: 1, a: 1, span: 1, font: 1, u: 1, sub: 1, sup: 1, img: 1 };

    function pushText(buf) {
      var text = buf.replace(/[ \t]+/g, ' ').replace(/^\n+|\n+$/g, '').trim();
      if (text) out.push(text);
    }

    function walk(node) {
      var textBuf = '';
      Array.prototype.forEach.call(node.childNodes, function (child) {
        if (child.nodeType === 3) {
          textBuf += child.nodeValue;
          return;
        }
        if (child.nodeType !== 1) return;
        var tag = child.tagName.toLowerCase();

        if (tag === 'br') {
          textBuf += '\n';
          return;
        }
        if (inlineTags[tag]) {
          textBuf += elementMarkdown(child);
          return;
        }

        if (textBuf.trim()) {
          pushText(textBuf);
          textBuf = '';
        }

        if (tag === 'ul' || tag === 'ol') {
          var i = 1;
          Array.prototype.forEach.call(child.children, function (li) {
            if (li.tagName.toLowerCase() !== 'li') return;
            out.push((tag === 'ul' ? '- ' : (i++) + '. ') + inlineMarkdown(li).trim());
          });
        } else if (tag === 'blockquote') {
          out.push('> ' + inlineMarkdown(child).trim().replace(/\n/g, '\n> '));
        } else if (tag === 'pre') {
          out.push('```\n' + child.textContent.replace(/\n$/, '') + '\n```');
        } else if (/^h[1-3]$/.test(tag)) {
          out.push(new Array(Number(tag[1]) + 1).join('#') + ' ' + inlineMarkdown(child).trim());
        } else if (tag === 'p') {
          var kids = Array.prototype.slice.call(child.children);
          var onlyImages = kids.length > 0 && kids.every(function (c) { return c.tagName.toLowerCase() === 'img'; });
          if (onlyImages) {
            kids.forEach(function (img) {
              out.push('![' + (img.getAttribute('alt') || '') + '](' + img.getAttribute('src') + ')');
            });
          } else {
            var text = inlineMarkdown(child).trim();
            if (text) out.push(text);
          }
        } else {
          walk(child);
        }
      });
      if (textBuf.trim()) pushText(textBuf);
    }

    walk(root);
    return out.join('\n\n');
  }

  // ---------- 草稿自动保存：一个用户一份草稿，与日期无关 ----------
  var draftStatus = document.getElementById('draft-status');
  var draftTimer = null;

  function serializeBlocks() {
    var blocks = {};
    editors.forEach(function (editor) {
      var body = editor.querySelector('.editor-body');
      var key = editor.getAttribute('data-field');
      if (body && key) blocks[key] = toMarkdown(body);
    });
    return blocks;
  }

  function saveDraft() {
    fetch('/draft', {
      method: 'POST',
      credentials: 'same-origin',
      headers: {
        'Content-Type': 'application/json',
        'X-Requested-With': 'daypost'
      },
      body: JSON.stringify({ blocks: serializeBlocks() })
    }).then(function (res) {
      if (!res.ok) throw new Error('draft save failed');
      if (draftStatus) draftStatus.hidden = false;
    }).catch(function () {
      // 草稿保存失败不打扰用户，提交时仍会按正式流程校验
    });
  }

  function scheduleDraft() {
    clearTimeout(draftTimer);
    draftTimer = setTimeout(saveDraft, 1200);
  }

  bodies.forEach(function (body) {
    body.addEventListener('input', scheduleDraft);
  });

  var form = document.getElementById('report-form');
  if (form) {
    form.addEventListener('submit', function () {
      editors.forEach(function (editor) {
        var body = editor.querySelector('.editor-body');
        var field = editor.querySelector('.editor-value');
        if (body && field) field.value = toMarkdown(body);
      });
    });
  }
})();

// ---------- 热力图悬停提示 ----------
(function () {
  var grid = document.querySelector('.hm-grid');
  if (!grid) return;

  var tip = document.createElement('div');
  tip.className = 'hm-tip';
  tip.hidden = true;
  document.body.appendChild(tip);

  function hide() { tip.hidden = true; }

  function show(cell) {
    var date = cell.getAttribute('data-date');
    var status = cell.getAttribute('data-status');
    if (!date) return;

    tip.innerHTML = '';
    var dateLine = document.createElement('span');
    dateLine.className = 'hm-tip-date';
    dateLine.textContent = date;
    var statusLine = document.createElement('span');
    statusLine.className = 'hm-tip-status';
    statusLine.textContent = status || '';
    tip.appendChild(dateLine);
    tip.appendChild(statusLine);
    tip.hidden = false;

    var rect = cell.getBoundingClientRect();
    var w = tip.offsetWidth;
    var h = tip.offsetHeight;
    var left = rect.left + rect.width / 2 - w / 2;
    left = Math.max(6, Math.min(left, window.innerWidth - w - 6));
    var top = rect.top - h - 6;
    if (top < 6) top = rect.bottom + 6;
    tip.style.left = left + 'px';
    tip.style.top = top + 'px';
  }

  grid.addEventListener('mouseover', function (e) {
    var cell = e.target.closest ? e.target.closest('.hm-cell') : null;
    if (cell) show(cell);
  });
  grid.addEventListener('mouseout', function (e) {
    var cell = e.target.closest ? e.target.closest('.hm-cell') : null;
    if (cell) hide();
  });
  window.addEventListener('scroll', hide, true);
  window.addEventListener('resize', hide);
  document.addEventListener('keydown', function (e) {
    if (e.key === 'Escape') hide();
  });
})();

// ---------- 顶栏头像菜单 ----------
(function () {
  var menu = document.getElementById('user-menu');
  var btn = document.getElementById('user-menu-btn');
  var panel = document.getElementById('user-menu-panel');
  if (!menu || !btn || !panel) return;

  var toggle = document.getElementById('um-recent-toggle');
  var recent = document.getElementById('um-recent');

  function closeMenu() {
    panel.hidden = true;
    btn.setAttribute('aria-expanded', 'false');
    if (toggle && recent) {
      recent.hidden = true;
      toggle.setAttribute('aria-expanded', 'false');
    }
  }

  function openMenu() {
    panel.hidden = false;
    btn.setAttribute('aria-expanded', 'true');
  }

  btn.addEventListener('click', function (e) {
    e.stopPropagation();
    if (panel.hidden) openMenu(); else closeMenu();
  });

  if (toggle && recent) {
    toggle.addEventListener('click', function (e) {
      e.stopPropagation();
      recent.hidden = !recent.hidden;
      toggle.setAttribute('aria-expanded', recent.hidden ? 'false' : 'true');
    });
  }

  document.addEventListener('click', function (e) {
    if (!menu.contains(e.target)) closeMenu();
  });
  document.addEventListener('keydown', function (e) {
    if (e.key === 'Escape') closeMenu();
  });
})();

// ---------- 教师首页：组折叠 + 报告/汇总弹窗 ----------
(function () {
  var backdrop = document.getElementById('modal-backdrop');
  var modalTitle = document.getElementById('modal-title');
  var modalSub = document.getElementById('modal-sub');
  var modalBody = document.getElementById('modal-body');
  var closeBtn = document.getElementById('modal-close');
  var lastTrigger = null;

  function closeModal() {
    if (!backdrop || backdrop.hidden) return;
    backdrop.hidden = true;
    document.body.style.overflow = '';
    if (lastTrigger && lastTrigger.focus) lastTrigger.focus();
  }

  function openModal(title, sub, html, trigger) {
    if (!backdrop) return;
    lastTrigger = trigger || null;
    modalTitle.textContent = title || '';
    modalSub.textContent = sub || '';
    modalBody.innerHTML = html || '';
    backdrop.hidden = false;
    document.body.style.overflow = 'hidden';
    if (closeBtn) closeBtn.focus();
  }

  if (backdrop) {
    if (closeBtn) closeBtn.addEventListener('click', closeModal);
    backdrop.addEventListener('click', function (e) {
      if (e.target === backdrop) closeModal();
    });
    document.addEventListener('keydown', function (e) {
      if (e.key === 'Escape' && !backdrop.hidden) closeModal();
    });
  }

  // 组折叠：点组标题展开/收起组员
  Array.prototype.forEach.call(document.querySelectorAll('[data-group-toggle]'), function (btn) {
    btn.addEventListener('click', function () {
      var id = btn.getAttribute('data-group-toggle');
      var body = document.getElementById('group-body-' + id);
      if (!body) return;
      var expanded = btn.getAttribute('aria-expanded') !== 'false';
      btn.setAttribute('aria-expanded', expanded ? 'false' : 'true');
      body.hidden = expanded;
    });
  });

  // 查看报告 / 汇总报告：弹出模态框，不替换整张卡片
  document.addEventListener('click', function (e) {
    var reportLink = e.target.closest ? e.target.closest('a[data-modal-report]') : null;
    if (reportLink) {
      e.preventDefault();
      var url = reportLink.getAttribute('href');
      var title = reportLink.getAttribute('data-report-title') || '报告';
      var sub = reportLink.getAttribute('data-report-sub') || '';
      fetch(url, { credentials: 'same-origin' })
        .then(function (res) {
          if (!res.ok) throw new Error('load failed');
          return res.text();
        })
        .then(function (html) {
          var doc = new DOMParser().parseFromString(html, 'text/html');
          var cardBody = doc.querySelector('.card-body');
          openModal(title, sub, cardBody ? cardBody.innerHTML : html, reportLink);
        })
        .catch(function () {
          // 取不到就退回到整页打开，保证功能可用
          window.location.href = url;
        });
      return;
    }
    var summary = e.target.closest ? e.target.closest('[data-modal-summary]') : null;
    if (summary) {
      var name = summary.getAttribute('data-group-name') || '';
      openModal(name + ' · 汇总报告', '', '', summary);
    }
  });
})();

// ---------- 前端先行页面的占位交互（数据提交暂未接入） ----------
(function () {
  // 标记了 data-stub 的表单只做视觉反馈，不真正提交
  document.addEventListener('submit', function (e) {
    var form = e.target;
    if (form && form.hasAttribute && form.hasAttribute('data-stub')) {
      e.preventDefault();
    }
  });

  // 带 data-confirm 的表单先弹出确认
  document.addEventListener('submit', function (e) {
    var form = e.target;
    if (!form || !form.hasAttribute || !form.hasAttribute('data-confirm')) return;
    if (!window.confirm(form.getAttribute('data-confirm') || '确认执行该操作？')) {
      e.preventDefault();
    }
  });

  // 教师首页：学生提交明细筛选（按组 + 搜索）
  var detailTable = document.querySelector('.detail-table[data-filterable]');
  var groupFilter = document.getElementById('group-filter');
  var studentSearch = document.getElementById('student-search');
  if (detailTable && groupFilter && studentSearch) {
    var applyDetailFilter = function () {
      var gid = groupFilter.value;
      var q = (studentSearch.value || '').trim().toLowerCase();
      Array.prototype.forEach.call(detailTable.querySelectorAll('tbody tr[data-group-id]'), function (tr) {
        var okGroup = gid === '0' || tr.getAttribute('data-group-id') === gid;
        var okText = !q || (tr.getAttribute('data-search') || '').toLowerCase().indexOf(q) >= 0;
        tr.hidden = !(okGroup && okText);
      });
    };
    groupFilter.addEventListener('change', applyDetailFilter);
    studentSearch.addEventListener('input', applyDetailFilter);
  }

  // 成员管理：搜索、添加/导入表单、批量操作、编辑弹窗
  var memberTable = document.getElementById('member-table');
  var memberSearch = document.getElementById('member-search');
  if (memberTable && memberSearch) {
    memberSearch.addEventListener('input', function () {
      var q = (memberSearch.value || '').trim().toLowerCase();
      Array.prototype.forEach.call(memberTable.querySelectorAll('tbody tr[data-search]'), function (tr) {
        tr.hidden = q !== '' && (tr.getAttribute('data-search') || '').toLowerCase().indexOf(q) < 0;
      });
    });
  }
  function resetEditorViews(root) {
    if (!root) return;
    Array.prototype.forEach.call(root.querySelectorAll('[data-editor-view]'), function (view) {
      view.hidden = view.getAttribute('data-editor-view') !== 'main';
    });
  }

  // 顶部自动消失提示
  Array.prototype.forEach.call(document.querySelectorAll('[data-toast]'), function (toast) {
    var duration = parseInt(toast.getAttribute('data-toast-duration') || '3800', 10);
    var dismissed = false;
    function dismiss() {
      if (dismissed) return;
      dismissed = true;
      toast.classList.add('is-hiding');
      toast.addEventListener('animationend', function () {
        if (toast.parentNode) toast.parentNode.removeChild(toast);
      }, { once: true });
      setTimeout(function () {
        if (toast.parentNode) toast.parentNode.removeChild(toast);
      }, 500);
    }
    setTimeout(dismiss, duration);
    toast.addEventListener('click', dismiss);
  });

  // 所属组选择弹窗（叠加在添加/编辑用户弹窗之上）
  var groupPickerModal = document.getElementById('group-picker-modal');
  var groupPickerList = document.getElementById('group-picker-list');
  var groupPickerChecks = groupPickerList ? groupPickerList.querySelectorAll('.group-picker-check') : [];
  var groupPickerMode = document.getElementById('group-picker-mode');
  var groupPickerSub = document.getElementById('group-picker-sub');
  var groupPickerAllRow = document.getElementById('group-picker-all-row');
  var groupPickerSearch = groupPickerModal ? groupPickerModal.querySelector('[data-picker-search]') : null;
  var pickerTarget = null;
  var groupNameById = {};
  Array.prototype.forEach.call(groupPickerChecks, function (box) {
    var label = box.closest ? box.closest('label') : null;
    var nameEl = label ? label.querySelector('.picker-name') : null;
    if (nameEl) groupNameById[box.value] = nameEl.textContent.trim();
  });
  function selectedGroupInputs(containerId) {
    var box = document.getElementById(containerId);
    if (!box) return [];
    return Array.prototype.slice.call(box.querySelectorAll('input[name=groups]')).map(function (input) {
      return input.value;
    });
  }
  function setSelectedGroupInputs(containerId, ids) {
    var box = document.getElementById(containerId);
    if (!box) return;
    box.innerHTML = '';
    ids.forEach(function (id) {
      var input = document.createElement('input');
      input.type = 'hidden';
      input.name = 'groups';
      input.value = id;
      box.appendChild(input);
    });
  }
  function updateGroupSummary(summaryId, ids, role) {
    var el = document.getElementById(summaryId);
    if (!el) return;
    if (ids.length) {
      el.textContent = ids.map(function (id) { return groupNameById[id] || id; }).join('、');
    } else {
      el.textContent = role === 'teacher' ? '未选择' : '未分组';
    }
  }
  function openGroupPicker(target) {
    if (!groupPickerModal) return;
    pickerTarget = target;
    var ids = selectedGroupInputs(target.inputsId);
    Array.prototype.forEach.call(groupPickerChecks, function (box) {
      var label = box.closest ? box.closest('label') : null;
      if (label) label.hidden = false;
      box.checked = ids.indexOf(box.value) >= 0;
    });
    if (groupPickerSearch) groupPickerSearch.value = '';
    if (groupPickerMode) groupPickerMode.textContent = target.allowMulti ? '所属组（可多选）' : '所属组（单选）';
    if (groupPickerSub) groupPickerSub.textContent = target.allowMulti ? '可选择多个组' : '只能选择一个组';
    if (groupPickerAllRow) groupPickerAllRow.hidden = !target.allowMulti;
    groupPickerModal.hidden = false;
    document.body.style.overflow = 'hidden';
    if (groupPickerSearch) groupPickerSearch.focus();
  }
  function closeGroupPicker(restoreFocus) {
    if (!groupPickerModal || groupPickerModal.hidden) return;
    groupPickerModal.hidden = true;
    var target = pickerTarget;
    pickerTarget = null;
    if (restoreFocus && target && target.trigger && target.trigger.focus) target.trigger.focus();
  }
  if (groupPickerModal && groupPickerList) {
    groupPickerList.addEventListener('change', function (e) {
      var allowMulti = pickerTarget ? pickerTarget.allowMulti : true;
      var el = e.target;
      var isBox = el && el.classList && el.classList.contains('group-picker-check');
      if (!allowMulti) {
        if (isBox && el.checked) {
          Array.prototype.forEach.call(groupPickerChecks, function (box) {
            if (box !== el) box.checked = false;
          });
        } else if (!isBox) {
          var first = null;
          Array.prototype.forEach.call(groupPickerChecks, function (box) {
            if (!box.checked) return;
            if (!first) first = box; else box.checked = false;
          });
        }
      }
    });
    var pickerDone = document.getElementById('group-picker-done');
    if (pickerDone) {
      pickerDone.addEventListener('click', function () {
        if (!pickerTarget) return;
        var ids = [];
        Array.prototype.forEach.call(groupPickerChecks, function (box) {
          if (!box.checked) return;
          if (!pickerTarget.allowMulti && ids.length >= 1) return;
          ids.push(box.value);
        });
        setSelectedGroupInputs(pickerTarget.inputsId, ids);
        updateGroupSummary(pickerTarget.summaryId, ids, pickerTarget.role);
        closeGroupPicker(true);
      });
    }
    Array.prototype.forEach.call(groupPickerModal.querySelectorAll('[data-picker-cancel]'), function (btn) {
      btn.addEventListener('click', function () { closeGroupPicker(true); });
    });
    groupPickerModal.addEventListener('click', function (e) {
      if (e.target === groupPickerModal) closeGroupPicker(true);
    });
    document.addEventListener('keydown', function (e) {
      if (e.key !== 'Escape' || groupPickerModal.hidden) return;
      e.preventDefault();
      e.stopPropagation();
      closeGroupPicker(true);
    }, true);
  }

  var addUserForm = document.getElementById('add-user-form');
  if (addUserForm) {
    var addUserRole = addUserForm.querySelector('select[name=role]');
    var addUserPickerBtn = addUserForm.querySelector('[data-group-picker="add"]');
    var syncAddGroup = function () {
      if (!addUserRole) return;
      var teacher = addUserRole.value === 'teacher';
      var ids = selectedGroupInputs('add-user-groups-inputs');
      if (!teacher && ids.length > 1) {
        ids = [ids[0]];
        setSelectedGroupInputs('add-user-groups-inputs', ids);
      }
      updateGroupSummary('add-user-groups-summary', selectedGroupInputs('add-user-groups-inputs'), addUserRole.value);
    };
    if (addUserRole) {
      addUserRole.addEventListener('change', syncAddGroup);
      syncAddGroup();
    }
    if (addUserPickerBtn) {
      addUserPickerBtn.addEventListener('click', function () {
        openGroupPicker({
          inputsId: 'add-user-groups-inputs',
          summaryId: 'add-user-groups-summary',
          allowMulti: addUserRole && addUserRole.value === 'teacher',
          role: addUserRole ? addUserRole.value : 'student',
          trigger: addUserPickerBtn
        });
      });
    }
  }

  // 批量选择
  var selectAll = document.getElementById('member-select-all');
  var batchCount = document.getElementById('batch-count');
  var batchApply = document.getElementById('batch-apply');
  var batchChecks = memberTable ? memberTable.querySelectorAll('.member-check') : [];
  function updateBatchUI() {
    if (!memberTable) return;
    var boxes = Array.prototype.slice.call(memberTable.querySelectorAll('.member-check:not(:disabled)'));
    var checked = boxes.filter(function (box) { return box.checked; });
    if (batchCount) batchCount.textContent = '已选 ' + checked.length + ' 人';
    if (batchApply) batchApply.disabled = checked.length === 0;
    if (selectAll) {
      selectAll.checked = boxes.length > 0 && checked.length === boxes.length;
      selectAll.indeterminate = checked.length > 0 && checked.length < boxes.length;
    }
  }
  if (memberTable) {
    Array.prototype.forEach.call(batchChecks, function (box) {
      box.addEventListener('change', updateBatchUI);
    });
    if (selectAll) {
      selectAll.addEventListener('change', function () {
        Array.prototype.forEach.call(batchChecks, function (box) {
          if (!box.disabled) box.checked = selectAll.checked;
        });
        updateBatchUI();
      });
    }
    updateBatchUI();
  }

  // 编辑成员弹窗
  var editBackdrop = document.getElementById('member-edit-backdrop');
  var editForm = document.getElementById('member-edit-form');
  if (editBackdrop && editForm && memberTable) {
    var editSub = document.getElementById('member-edit-sub');
    var editDisplay = document.getElementById('member-edit-display');
    var editRole = document.getElementById('member-edit-role');
    var editGroupRow = document.getElementById('member-edit-group-row');
    var editGroupsSummary = document.getElementById('member-edit-groups-summary');
    var editPickerBtn = editForm.querySelector('[data-group-picker="edit"]');
    var editStatus = document.getElementById('member-edit-status');
    var editAdmin = document.getElementById('member-edit-admin');
    var editResetForm = document.getElementById('member-reset-form');
    var editTrigger = null;

    var syncEditGroupState = function () {
      var role = editRole.value;
      var original = editForm.getAttribute('data-original-role');
      var showGroupRow = role === 'student' || (role === 'teacher' && original !== 'teacher');
      if (editGroupRow) editGroupRow.hidden = !showGroupRow;
      if (!showGroupRow) {
        setSelectedGroupInputs('member-edit-groups-inputs', []);
        return;
      }
      var ids = selectedGroupInputs('member-edit-groups-inputs');
      if (role === 'student' && ids.length > 1) {
        ids = [ids[0]];
        setSelectedGroupInputs('member-edit-groups-inputs', ids);
      }
      updateGroupSummary('member-edit-groups-summary', selectedGroupInputs('member-edit-groups-inputs'), role);
    };
    var closeEdit = function () {
      if (groupPickerModal && !groupPickerModal.hidden) closeGroupPicker(false);
      if (editBackdrop.hidden) return;
      editBackdrop.hidden = true;
      document.body.style.overflow = '';
      if (editTrigger && editTrigger.focus) editTrigger.focus();
    };
    var openEdit = function (trigger) {
      var row = trigger.closest('tr');
      if (!row) return;
      editTrigger = trigger;
      editBackdrop.hidden = false;
      document.body.style.overflow = 'hidden';
      var memberID = row.getAttribute('data-member-id');
      editForm.action = '/members/' + memberID;
      if (editResetForm) editResetForm.action = '/members/' + memberID + '/reset-password';
      editForm.setAttribute('data-original-role', row.getAttribute('data-role') || 'student');
      if (editSub) editSub.textContent = row.getAttribute('data-username') || '';
      editDisplay.value = row.getAttribute('data-display-name') || '';
      editRole.value = row.getAttribute('data-role') || 'student';
      var groupID = row.getAttribute('data-group-id') || '0';
      setSelectedGroupInputs('member-edit-groups-inputs', groupID !== '0' ? [groupID] : []);
      editStatus.value = row.getAttribute('data-active') === '1' ? 'active' : 'disabled';
      editAdmin.checked = row.getAttribute('data-admin') === '1';
      syncEditGroupState();
      editDisplay.focus();
    };
    Array.prototype.forEach.call(memberTable.querySelectorAll('[data-edit-member]'), function (btn) {
      btn.addEventListener('click', function () { openEdit(btn); });
    });
    if (editRole) editRole.addEventListener('change', syncEditGroupState);
    if (editPickerBtn) {
      editPickerBtn.addEventListener('click', function () {
        openGroupPicker({
          inputsId: 'member-edit-groups-inputs',
          summaryId: 'member-edit-groups-summary',
          allowMulti: editRole.value === 'teacher',
          role: editRole.value,
          trigger: editPickerBtn
        });
      });
    }
    var editClose = document.getElementById('member-edit-close');
    var editCancel = document.getElementById('member-edit-cancel');
    if (editClose) editClose.addEventListener('click', closeEdit);
    if (editCancel) editCancel.addEventListener('click', closeEdit);
    editBackdrop.addEventListener('click', function (e) {
      if (e.target === editBackdrop) closeEdit();
    });
    document.addEventListener('keydown', function (e) {
      if (e.key === 'Escape') closeEdit();
    });
  }

  // 组管理：编辑分组以居中弹窗打开，不替换现有卡片
  var groupEditBackdrop = document.getElementById('group-edit-backdrop');
  if (groupEditBackdrop) {
    var groupEditTrigger = null;
    var closeGroupEdit = function () {
      if (groupEditBackdrop.hidden) return;
      groupEditBackdrop.hidden = true;
      document.body.style.overflow = '';
      if (groupEditTrigger && groupEditTrigger.focus) groupEditTrigger.focus();
    };
    var openGroupEdit = function (trigger) {
      groupEditTrigger = trigger || null;
      groupEditBackdrop.hidden = false;
      document.body.style.overflow = 'hidden';
      resetEditorViews(groupEditBackdrop.querySelector('[data-editor-root]'));
      var closeBtn = groupEditBackdrop.querySelector('[data-close-group-edit]');
      if (closeBtn) closeBtn.focus();
    };
    Array.prototype.forEach.call(document.querySelectorAll('[data-open-group-edit]'), function (trigger) {
      trigger.addEventListener('click', function (e) {
        e.preventDefault();
        openGroupEdit(trigger);
      });
    });
    Array.prototype.forEach.call(groupEditBackdrop.querySelectorAll('[data-close-group-edit]'), function (btn) {
      btn.addEventListener('click', closeGroupEdit);
    });
    groupEditBackdrop.addEventListener('click', function (e) {
      if (e.target === groupEditBackdrop) closeGroupEdit();
    });
    document.addEventListener('keydown', function (e) {
      if (e.key === 'Escape') closeGroupEdit();
    });
  }

  // 通用悬浮弹窗：添加用户、导入学生、新建组
  var genericModals = Array.prototype.slice.call(document.querySelectorAll('.modal-backdrop')).filter(function (modal) {
    return modal.id !== 'member-edit-backdrop' && modal.id !== 'group-edit-backdrop' && modal.id !== 'modal-backdrop';
  });
  if (genericModals.length) {
    var genericTrigger = null;
    var closeGeneric = function (modal) {
      if (!modal || modal.hidden) return;
      modal.hidden = true;
      var anyOpen = Array.prototype.some.call(document.querySelectorAll('.modal-backdrop'), function (item) {
        return !item.hidden;
      });
      if (!anyOpen) document.body.style.overflow = '';
      if (genericTrigger && genericTrigger.focus) genericTrigger.focus();
    };
    var openGeneric = function (modal, trigger) {
      if (!modal) return;
      genericTrigger = trigger || null;
      modal.hidden = false;
      document.body.style.overflow = 'hidden';
      resetEditorViews(modal.querySelector('[data-editor-root]'));
      var field = modal.querySelector('input:not([type=hidden]), select, textarea') || modal.querySelector('button');
      if (field) field.focus();
    };
    Array.prototype.forEach.call(document.querySelectorAll('[data-modal-open]'), function (btn) {
      btn.addEventListener('click', function (e) {
        e.preventDefault();
        openGeneric(document.getElementById(btn.getAttribute('data-modal-open')), btn);
      });
    });
    Array.prototype.forEach.call(document.querySelectorAll('[data-modal-close]'), function (btn) {
      btn.addEventListener('click', function () {
        closeGeneric(btn.closest('.modal-backdrop'));
      });
    });
    genericModals.forEach(function (modal) {
      modal.addEventListener('click', function (e) {
        if (e.target === modal) closeGeneric(modal);
      });
    });
    document.addEventListener('keydown', function (e) {
      if (e.key !== 'Escape') return;
      genericModals.forEach(function (modal) { closeGeneric(modal); });
    });
    genericModals.forEach(function (modal) {
      if (modal.hasAttribute('data-auto-open')) openGeneric(modal, null);
    });
  }

  // 分组编辑器：选择器搜索与全选
  Array.prototype.forEach.call(document.querySelectorAll('[data-picker-search]'), function (input) {
    var target = document.getElementById(input.getAttribute('data-picker-search'));
    if (!target) return;
    input.addEventListener('input', function () {
      var q = (input.value || '').trim().toLowerCase();
      Array.prototype.forEach.call(target.querySelectorAll('.picker-item'), function (item) {
        item.hidden = q !== '' && (item.getAttribute('data-search') || '').toLowerCase().indexOf(q) < 0;
      });
    });
  });
  Array.prototype.forEach.call(document.querySelectorAll('[data-picker-all]'), function (toggle) {
    var target = document.getElementById(toggle.getAttribute('data-picker-all'));
    if (!target) return;
    toggle.addEventListener('change', function () {
      Array.prototype.forEach.call(target.querySelectorAll('.picker-item:not([hidden]) input[type=checkbox]'), function (box) {
        box.checked = toggle.checked;
      });
      target.dispatchEvent(new Event('change', { bubbles: true }));
    });
  });

  // 弹窗/分组编辑器：浏览列表子菜单
  Array.prototype.forEach.call(document.querySelectorAll('[data-editor-open]'), function (btn) {
    btn.addEventListener('click', function () {
      var editor = btn.closest('[data-editor-root]');
      if (!editor) return;
      var target = btn.getAttribute('data-editor-open');
      Array.prototype.forEach.call(editor.querySelectorAll('[data-editor-view]'), function (view) {
        view.hidden = view.getAttribute('data-editor-view') !== target;
      });
      var input = editor.querySelector('[data-editor-view="' + target + '"] [data-picker-search]');
      if (input) {
        input.value = '';
        input.dispatchEvent(new Event('input'));
        input.focus();
      }
    });
  });
  Array.prototype.forEach.call(document.querySelectorAll('[data-editor-back]'), function (btn) {
    btn.addEventListener('click', function () {
      var editor = btn.closest('[data-editor-root]');
      if (editor) resetEditorViews(editor);
    });
  });
})();

// ---------- 热力图：列宽固定，按卡片宽度自动决定显示多少列 ----------
(function () {
  var COL_PITCH = 15; // 12px 单元格 + 3px 列间距
  var GUTTER = 31; // 24px 星期标签列 + 7px 间距
  var FADE_WEEKS = 7; // 可见区域最左侧约一个半月的淡出过渡
  var FADE_CLASSES = ['fade-1', 'fade-2', 'fade-3', 'fade-4', 'fade-5', 'fade-6', 'fade-7'];
  var scrolls = document.querySelectorAll('.hm-scroll');
  if (!scrolls.length) return;

  function setFade(cell, level) {
    for (var k = 0; k < FADE_CLASSES.length; k++) cell.classList.remove(FADE_CLASSES[k]);
    if (level > 0) cell.classList.add('fade-' + level);
  }

  function layout(scroll) {
    var grid = scroll.querySelector('.hm-grid');
    var months = scroll.querySelector('.hm-months');
    if (!grid || !months) return;
    var cells = grid.children;
    var labels = months.children;
    var total = Math.floor(cells.length / 7);
    if (total === 0) return;
    var avail = scroll.clientWidth - GUTTER;
    var visible = Math.floor((avail + 3) / COL_PITCH);
    if (visible < 1) visible = 1;
    if (visible > total) visible = total;
    var hiddenCols = total - visible;
    for (var c = 0; c < total; c++) {
      var hide = c < hiddenCols;
      var pos = c - hiddenCols;
      var fadeLevel = !hide && pos < FADE_WEEKS ? FADE_WEEKS - pos : 0;
      for (var r = 0; r < 7; r++) {
        var cell = cells[c * 7 + r];
        if (!cell) continue;
        cell.hidden = hide;
        setFade(cell, fadeLevel);
      }
    }
    for (var i = 0; i < labels.length; i++) {
      labels[i].hidden = i < hiddenCols;
    }
  }

  var relayout = function () {
    Array.prototype.forEach.call(scrolls, layout);
  };
  relayout();
  var resizeTimer = null;
  window.addEventListener('resize', function () {
    window.clearTimeout(resizeTimer);
    resizeTimer = window.setTimeout(relayout, 60);
  });
})();
