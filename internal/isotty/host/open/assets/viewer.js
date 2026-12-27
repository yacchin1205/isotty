// The viewer lets the human comment on what the agent showed them: a line
// or a range of a text, a block of a Markdown page, a spot or an area of
// an image or of a PDF's page, a moment of a video or a sound, a cell of a notebook, a line
// or a block of it or one of its outputs, or the file as a whole. The
// comments go to the server beside the project, where the sync carries
// them into the VM.
(function () {
  'use strict';
  const kind = document.body.dataset.kind;
  const reviewsURL = document.body.dataset.reviews;
  const content = document.getElementById('content');
  const list = document.getElementById('list');
  const status = document.getElementById('status');
  let comments = [];
  let fileSHA = '';
  let selection = null; // the anchor being composed

  function say(text) {
    status.textContent = text;
  }

  // A drag that selects text ends in a click; it is a selection to copy,
  // not a block to comment on, and opening the composer would drop it.
  function selecting() {
    const s = window.getSelection();
    return s !== null && !s.isCollapsed && content.contains(s.anchorNode);
  }

  // Copy puts text on the clipboard and says so; the page is served from
  // the loopback, which the browser lets write to it.
  function copy(text, button) {
    navigator.clipboard.writeText(text).then(() => {
      const label = button.textContent;
      button.textContent = 'Copied';
      setTimeout(() => { button.textContent = label; }, 1200);
    }, (err) => say('Copying failed: ' + err.message));
  }

  // A text on the page is a table, a row per line, and the browser's own
  // copy of one leaves the empty lines out: so what is selected is copied
  // as its lines, cut where the selection is.
  document.addEventListener('copy', (event) => {
    const s = window.getSelection();
    if (!s.rangeCount) return;
    const range = s.getRangeAt(0);
    const at = range.commonAncestorContainer;
    const table = (at.nodeType === Node.ELEMENT_NODE ? at : at.parentNode).closest('table.text');
    if (!table) return;
    const lines = [];
    for (const cell of table.querySelectorAll('td.c')) {
      if (!range.intersectsNode(cell)) continue;
      const part = document.createRange();
      part.selectNodeContents(cell);
      if (range.compareBoundaryPoints(Range.START_TO_START, part) > 0) part.setStart(range.startContainer, range.startOffset);
      if (range.compareBoundaryPoints(Range.END_TO_END, part) < 0) part.setEnd(range.endContainer, range.endOffset);
      lines.push(part.toString());
    }
    if (!lines.length) return;
    event.clipboardData.setData('text/plain', lines.join('\n'));
    event.preventDefault();
  });

  // A Markdown file is shown as a page or as its source, line by line, from
  // which a part of it is copied as Markdown. Both carry the same lines,
  // so the place read and the comments are the same in either.
  const page = document.getElementById('page');
  const source = document.getElementById('source');
  if (kind === 'markdown') {
    const button = document.createElement('button');
    button.id = 'as-source';
    const name = () => {
      button.textContent = source.hidden ? 'Source' : 'Page';
      button.title = source.hidden ? 'Show the Markdown source' : 'Show the file as a page';
    };
    const header = document.querySelector('header');
    // The first line shown below the header, by more than a sliver.
    const lineRead = () => {
      const top = header.getBoundingClientRect().bottom;
      const shown = source.hidden ? page.querySelectorAll('[data-lines]') : source.querySelectorAll('td.n');
      for (const el of shown) {
        if (el.getBoundingClientRect().bottom > top + 1 && !el.querySelector('[data-lines]')) return parseInt(el.dataset.lines || el.dataset.line, 10);
      }
      return null;
    };
    button.addEventListener('click', () => {
      // An empty line has no block of its own; the next block is its place.
      const line = window.scrollY > 0 ? lineRead() : null;
      source.hidden = !source.hidden;
      page.hidden = !source.hidden;
      content.classList.toggle('as-source', !source.hidden);
      name();
      const target = line === null ? null : source.hidden ? blocksOver(page, [line, Infinity])[0] : row(source, line);
      if (target) window.scrollBy(0, target.getBoundingClientRect().top - header.getBoundingClientRect().bottom);
      else window.scrollTo(0, 0);
    });
    name();
    header.appendChild(button);
  }

  // The file as it is, not as the page shows it, for a text, a Markdown
  // page or a notebook.
  const rawURL = document.body.dataset.raw;
  if (rawURL && (kind === 'text' || kind === 'markdown' || kind === 'notebook')) {
    const button = document.createElement('button');
    button.id = 'copy';
    button.textContent = 'Copy file';
    button.title = 'Copy the whole file as it is';
    button.addEventListener('click', () => {
      fetch(rawURL).then((r) => {
        if (!r.ok) throw new Error('the file could not be read (' + r.status + ')');
        return r.text();
      }).then((text) => copy(text, button), (err) => say('Copying failed: ' + err.message));
    });
    document.querySelector('header').appendChild(button);
  }

  // Each code block of a Markdown page gets its own copy button.
  for (const pre of content.querySelectorAll(':is(.markdown, .md) pre')) {
    const button = document.createElement('button');
    button.className = 'copy-block';
    button.textContent = 'Copy';
    button.addEventListener('click', (event) => {
      event.stopPropagation();
      copy(pre.querySelector('code') ? pre.querySelector('code').textContent : pre.textContent, button);
    });
    pre.appendChild(button);
  }

  async function call(method, body) {
    const res = await fetch(reviewsURL, {
      method,
      headers: body ? { 'content-type': 'application/json' } : {},
      body: body ? JSON.stringify(body) : undefined,
    });
    if (!res.ok) {
      let reason = res.statusText;
      try { reason = (await res.json()).error || reason; } catch (e) { /* not JSON */ }
      throw new Error(reason);
    }
    return res.json();
  }

  async function load() {
    try {
      const answer = await call('GET');
      comments = answer.comments;
      fileSHA = answer.file_sha256;
      render();
      say('');
    } catch (err) {
      say('comments could not be loaded: ' + err.message);
    }
  }

  function lineWords(lines) {
    return lines[0] === lines[1] ? 'line ' + lines[0] : 'lines ' + lines[0] + '–' + lines[1];
  }

  function where(anchor) {
    if (anchor.cell) {
      const cell = 'cell ' + anchor.cell;
      if (anchor.output) return cell + ', output ' + anchor.output;
      if (anchor.lines) return cell + ', ' + lineWords(anchor.lines);
      return cell;
    }
    if (anchor.lines) {
      return lineWords(anchor.lines);
    }
    if (anchor.page) {
      const on = 'page ' + anchor.page + ', ';
      if (anchor.point) return on + 'at (' + pct(anchor.point[0]) + ', ' + pct(anchor.point[1]) + ')';
      return on + 'area at (' + pct(anchor.rect[0]) + ', ' + pct(anchor.rect[1]) + ') ' + pct(anchor.rect[2]) + ' × ' + pct(anchor.rect[3]) + (anchor.quote ? ': “' + anchor.quote + '”' : '');
    }
    if (anchor.point) {
      return 'at (' + pct(anchor.point[0]) + ', ' + pct(anchor.point[1]) + ')';
    }
    if (anchor.rect) {
      return 'area at (' + pct(anchor.rect[0]) + ', ' + pct(anchor.rect[1]) + ') ' + pct(anchor.rect[2]) + ' × ' + pct(anchor.rect[3]);
    }
    if (anchor.time !== undefined) {
      return 'at ' + clock(anchor.time);
    }
    return 'the whole file';
  }

  function clock(seconds) {
    const m = Math.floor(seconds / 60);
    const s = (seconds - m * 60).toFixed(1);
    return m + ':' + (s < 10 ? '0' : '') + s;
  }

  function pct(v) {
    return Math.round(v * 100) + '%';
  }

  // --- selection by kind ---

  // A notebook holds a text or a Markdown page per cell, and an anchor in
  // one names the cell; elsewhere the whole page is the one text.
  function scopeOf(anchor) {
    if (!anchor.cell) return content;
    return content.querySelector('section.cell[data-cell="' + anchor.cell + '"]');
  }

  function cellAnchor(section) {
    if (!section) return {};
    const anchor = { cell: Number(section.dataset.cell) };
    if (section.dataset.cellId) anchor.cell_id = section.dataset.cellId;
    return anchor;
  }

  function row(scope, n) {
    const number = scope && scope.querySelector('td.n[data-line="' + n + '"]');
    return number ? number.parentNode : null;
  }

  function unselect() {
    for (const el of content.querySelectorAll('.sel')) el.classList.remove('sel');
  }

  function selectLines(section, from, to) {
    const scope = section || content;
    const first = row(scope, from);
    selection = Object.assign(cellAnchor(section), { lines: [from, to], quote: first ? first.querySelector('.c').textContent.trim().slice(0, 200) : '' });
    unselect();
    for (let n = from; n <= to; n++) {
      const r = row(scope, n);
      if (r) r.classList.add('sel');
    }
    compose();
  }

  if (kind === 'text' || kind === 'markdown' || kind === 'notebook') {
    let last = null;
    let lastSection = null;
    content.addEventListener('click', (event) => {
      const number = event.target.closest('td.n');
      if (!number) return;
      const section = number.closest('section.cell');
      const n = Number(number.dataset.line);
      if (event.shiftKey && last !== null && section === lastSection) {
        selectLines(section, Math.min(last, n), Math.max(last, n));
      } else {
        last = n;
        lastSection = section;
        selectLines(section, n, n);
      }
    });
  }

  if (kind === 'markdown' || kind === 'notebook') {
    content.addEventListener('click', (event) => {
      if (event.target.closest('a') || event.target.closest('.output') || event.target.closest('button') || selecting()) return;
      const block = event.target.closest('[data-lines]');
      if (!block) return;
      const [from, to] = block.dataset.lines.split('-').map(Number);
      unselect();
      block.classList.add('sel');
      selection = Object.assign(cellAnchor(block.closest('section.cell')), { lines: [from, to], quote: block.textContent.trim().replace(/\s+/g, ' ').slice(0, 200) });
      compose();
    });
  }

  // A cell or an output is commented on as a whole by its label; what an
  // HTML output shows is in a frame that runs no script, so nothing in it
  // can be pointed at.
  if (kind === 'notebook') {
    content.addEventListener('click', (event) => {
      const label = event.target.closest('.label');
      if (!label) return;
      const output = label.closest('.output');
      selection = cellAnchor(label.closest('section.cell'));
      if (output) selection.output = Number(output.dataset.output);
      unselect();
      label.classList.add('sel');
      compose();
    });
    // The frame has the server's origin but runs nothing, so the viewer
    // reads how tall its document is.
    const fit = (frame) => {
      const doc = frame.contentDocument;
      if (doc && doc.documentElement) frame.style.height = doc.documentElement.scrollHeight + 'px';
    };
    for (const frame of content.querySelectorAll('iframe.html')) {
      frame.addEventListener('load', () => {
        fit(frame);
        for (const image of frame.contentDocument.images) image.addEventListener('load', () => fit(frame));
      });
    }
  }

  // A click on a picture is a spot of it, a drag an area, in fractions of
  // its size; anchored() adds what else says where, a PDF's page and the
  // text under the area.
  function pointable(canvas, picture, anchored) {
    let start = null;
    const fraction = (event) => {
      const box = picture.getBoundingClientRect();
      return [clamp((event.clientX - box.left) / box.width), clamp((event.clientY - box.top) / box.height)];
    };
    canvas.addEventListener('mousedown', (event) => {
      if (event.button !== 0) return;
      start = fraction(event);
      event.preventDefault();
    });
    canvas.addEventListener('mouseup', async (event) => {
      if (!start) return;
      const end = fraction(event);
      const w = Math.abs(end[0] - start[0]);
      const h = Math.abs(end[1] - start[1]);
      const from = start;
      start = null;
      if (w < 0.01 && h < 0.01) {
        selection = await anchored({ point: round(end) });
      } else {
        selection = await anchored({ rect: round([Math.min(from[0], end[0]), Math.min(from[1], end[1]), w, h]) });
      }
      render();
      compose();
    });
  }

  if (kind === 'image') {
    const image = document.getElementById('image');
    pointable(content.querySelector('.canvas'), image, (anchor) => anchor);
    // An image's own size is its pixels, of which a large one keeps the
    // detail that fitting loses.
    const scaled = () => scalable({
      what: 'image',
      steps: [10, 25, 50, 75, 100, 150, 200, 300, 400, 800, 1600],
      shown: () => image.getBoundingClientRect().width / image.naturalWidth * 100,
      part: () => image,
      size: (scale) => { image.style.width = scale === null ? '' : image.naturalWidth * scale / 100 + 'px'; },
    });
    if (image.complete) scaled();
    else image.addEventListener('load', scaled, { once: true });
  }

  // A picture, an image or a PDF's pages, is shown fitted to the width of
  // the window or at a scale of its own size: shown() is the scale it is
  // at, part() the element of it in view, and size() puts it at a scale,
  // or fits it at null. A scaled picture scrolls within the content, so the
  // comments stay beside it. A spot is a fraction of the picture, the same
  // at any scale.
  function scalable({ what, steps, shown, part, size }) {
    const header = document.querySelector('header');
    const bar = document.createElement('span');
    bar.id = 'zoom-bar';
    bar.innerHTML = '<button id="zoom-fit"></button><button id="zoom-out" title="Smaller">−</button>' +
      '<input id="zoom" inputmode="numeric" title="Scale, in percent of the ' + what + '\'s own size"><span>%</span>' +
      '<button id="zoom-in" title="Larger">+</button>';
    header.appendChild(bar);
    const fit = bar.querySelector('#zoom-fit');
    const field = bar.querySelector('#zoom');
    let scale = null; // percent of the picture's own size, or null when fitted
    const name = () => {
      fit.textContent = scale === null ? 'Actual size' : 'Fit';
      fit.title = scale === null ? 'Show the ' + what + ' at its own size' : 'Fit the ' + what + ' to the width of the window';
      field.value = scale === null ? Math.round(shown()) : scale;
    };
    // The part of the window the image is seen in.
    const view = () => {
      const box = content.getBoundingClientRect();
      const top = Math.max(box.top, header.getBoundingClientRect().bottom);
      return [(box.left + Math.min(box.right, window.innerWidth)) / 2, (top + Math.min(box.bottom, window.innerHeight)) / 2];
    };
    const set = (next) => {
      // What was in the middle stays there.
      const [x, y] = view();
      const picture = part();
      const before = picture.getBoundingClientRect();
      const at = [clamp((x - before.left) / before.width), clamp((y - before.top) / before.height)];
      scale = next;
      content.classList.toggle('zoomed', scale !== null);
      size(scale);
      name();
      const after = picture.getBoundingClientRect();
      const [nx, ny] = view();
      const dx = after.left + at[0] * after.width - nx;
      const dy = after.top + at[1] * after.height - ny;
      if (scale === null) window.scrollBy(0, dy);
      else content.scrollBy(dx, dy);
    };
    fit.addEventListener('click', () => set(scale === null ? 100 : null));
    bar.querySelector('#zoom-in').addEventListener('click', () => {
      const from = scale === null ? Math.round(shown()) : scale;
      set(steps.find((s) => s > from) || steps[steps.length - 1]);
    });
    bar.querySelector('#zoom-out').addEventListener('click', () => {
      const from = scale === null ? Math.round(shown()) : scale;
      set(steps.slice().reverse().find((s) => s < from) || steps[0]);
    });
    field.addEventListener('change', () => {
      const asked = Number(field.value);
      if (Number.isFinite(asked) && asked >= steps[0] && asked <= steps[steps.length - 1]) {
        say('');
        set(asked);
        return;
      }
      say('The scale is a number from ' + steps[0] + ' to ' + steps[steps.length - 1] + '.');
      name();
    });
    window.addEventListener('resize', name);
    name();
  }

  // A PDF is drawn page by page by PDF.js, which the server holds. A page
  // takes a comment on a spot or an area like an image does, and an area
  // quotes the text in it, which finds the place in the source the PDF was
  // made from and again when the PDF has been made anew.
  if (kind === 'pdf') {
    const holder = document.getElementById('pdf');
    const base = holder.dataset.pdfjs;
    (async () => {
      const pdfjs = await import(base + 'build/pdf.min.mjs');
      pdfjs.GlobalWorkerOptions.workerSrc = base + 'build/pdf.worker.min.mjs';
      const doc = await pdfjs.getDocument({
        url: rawURL,
        cMapUrl: base + 'cmaps/',
        standardFontDataUrl: base + 'standard_fonts/',
        wasmUrl: base + 'wasm/',
        isEvalSupported: false,
        enableXfa: false,
      }).promise;
      holder.textContent = '';
      const width = Math.min(holder.clientWidth || 800, 1000);
      // Every page has its place at its size from the start, so that a
      // comment's mark has where to go and the scroll does not jump; a
      // page is drawn when it comes near the screen, so that a long PDF
      // opens at once. It is drawn anew at each scale, at the size it has
      // then: a drawing under way is given up, and one that began at
      // another scale leaves the page to the later.
      const turns = new Map();
      const tasks = new Map();
      const draw = async (n, canvas) => {
        const turn = (turns.get(n) || 0) + 1;
        turns.set(n, turn);
        const before = tasks.get(n);
        if (before) {
          before.cancel();
          await before.promise.catch(() => {});
        }
        const page = await doc.getPage(n);
        if (turns.get(n) !== turn) return;
        const unscaled = page.getViewport({ scale: 1 });
        const drawing = canvas.querySelector('canvas');
        const viewport = page.getViewport({ scale: parseFloat(drawing.style.width) / unscaled.width * (window.devicePixelRatio || 1) });
        drawing.width = viewport.width;
        drawing.height = viewport.height;
        const task = page.render({ canvas: drawing, viewport });
        tasks.set(n, task);
        try {
          await task.promise;
        } catch (err) {
          if (turns.get(n) !== turn) return;
          throw err;
        }
        canvas.classList.add('drawn');
      };
      const near = new IntersectionObserver((entries) => {
        for (const entry of entries) {
          if (!entry.isIntersecting) continue;
          near.unobserve(entry.target);
          const n = Number(entry.target.dataset.page);
          draw(n, entry.target).catch((err) => say('page ' + n + ' could not be drawn: ' + err.message));
        }
      }, { rootMargin: '100% 0px' });

      // The text of a page, as one string, and where each piece of it is
      // on the page in fractions of its size; read once, when a comment
      // quotes it or a search looks into it.
      const texts = new Map();
      const textOf = async (n) => {
        if (!texts.has(n)) {
          texts.set(n, (async () => {
            const page = await doc.getPage(n);
            const unscaled = page.getViewport({ scale: 1 });
            const content = await page.getTextContent();
            let str = '';
            const pieces = [];
            for (const item of content.items) {
              if (!item.str) continue;
              // The piece's box from its baseline origin, its width and
              // its font's height.
              const [a, b, , , e, f] = pdfjs.Util.transform(unscaled.transform, item.transform);
              const height = Math.hypot(a, b);
              pieces.push({ start: str.length, end: str.length + item.str.length, x: e / unscaled.width, y: (f - height) / unscaled.height, w: item.width / unscaled.width, h: height / unscaled.height });
              str += item.str + (item.hasEOL ? ' ' : '');
            }
            return { str, pieces };
          })());
        }
        return texts.get(n);
      };

      const pages = [];
      // A page's own size: a point of the PDF is 1/72 inch, and a CSS
      // pixel 1/96.
      const own = [];
      // Fitted, every page is as wide as the window lets it be; at a
      // scale, each is that part of its own size.
      const size = (scale) => {
        pages.forEach((canvas, i) => {
          const drawing = canvas.querySelector('canvas');
          const w = scale === null ? width : own[i].width * scale / 100;
          drawing.style.width = w + 'px';
          drawing.style.height = w * own[i].height / own[i].width + 'px';
          canvas.classList.remove('drawn');
          near.unobserve(canvas);
          near.observe(canvas);
        });
      };
      for (let n = 1; n <= doc.numPages; n++) {
        const page = await doc.getPage(n);
        const unscaled = page.getViewport({ scale: 96 / 72 });
        own.push({ width: unscaled.width, height: unscaled.height });
        const canvas = document.createElement('div');
        canvas.className = 'canvas page';
        canvas.dataset.page = n;
        const drawing = document.createElement('canvas');
        canvas.append(drawing);
        holder.append(canvas);
        pages.push(canvas);
        pointable(canvas, drawing, async (anchor) => {
          anchor = Object.assign({ page: n }, anchor);
          if (anchor.rect) {
            const quote = quoteOf(await textOf(n), anchor.rect);
            if (quote) anchor.quote = quote;
          }
          return anchor;
        });
      }
      size(null);
      const showing = toolbar(doc.numPages, pages, textOf);
      scalable({
        what: 'page',
        steps: [25, 50, 75, 100, 125, 150, 200, 300, 400],
        shown: () => pages[showing() - 1].getBoundingClientRect().width / own[showing() - 1].width * 100,
        part: () => pages[showing() - 1],
        size,
      });
      render();
    })().catch((err) => {
      say('the PDF could not be drawn: ' + err.message);
    });
  }

  // The text of a PDF's page whose pieces have their middle inside an area
  // given in fractions of the page, as one line.
  function quoteOf(text, [x, y, w, h]) {
    const inside = text.pieces.filter((p) => {
      const cx = p.x + p.w / 2;
      const cy = p.y + p.h / 2;
      return cx >= x && cx <= x + w && cy >= y && cy <= y + h;
    });
    return inside.map((p) => text.str.slice(p.start, p.end) + (text.str[p.end] === ' ' ? ' ' : '')).join('').replace(/\s+/g, ' ').trim();
  }

  // The PDF's toolbar in the header: the first, the previous, a given, the
  // next and the last page, and a search through the text of every page,
  // which the browser's own search cannot see in a drawing.
  function toolbar(count, pages, textOf) {
    const bar = document.createElement('span');
    bar.id = 'pdf-bar';
    bar.innerHTML = '<button data-go="first" title="First page">«</button><button data-go="prev" title="Previous page">‹</button>' +
      '<input id="page-no" type="number" min="1" title="Page"> / <span id="page-count"></span>' +
      '<button data-go="next" title="Next page">›</button><button data-go="last" title="Last page">»</button>' +
      '<input id="find" type="search" placeholder="Find in the PDF" title="Enter for the next match, Shift+Enter for the previous">' +
      '<button id="find-prev" title="Previous match">↑</button><button id="find-next" title="Next match">↓</button><span id="find-count"></span>';
    document.querySelector('header .path').after(bar);
    const pageNo = bar.querySelector('#page-no');
    pageNo.max = count;
    bar.querySelector('#page-count').textContent = count;

    // The page shown is the one that takes the most of the screen below
    // the header, the earlier one of two that take as much.
    const header = document.querySelector('header');
    let current = 1;
    const showing = () => {
      const top = header.getBoundingClientRect().bottom;
      const bottom = window.innerHeight;
      // The first page that reaches below the header.
      let lo = 0;
      let hi = pages.length - 1;
      while (lo < hi) {
        const mid = Math.floor((lo + hi) / 2);
        if (pages[mid].getBoundingClientRect().bottom <= top) lo = mid + 1; else hi = mid;
      }
      let best = lo;
      let most = -1;
      for (let i = lo; i < pages.length; i++) {
        const box = pages[i].getBoundingClientRect();
        if (box.top >= bottom) break;
        const seen = Math.min(box.bottom, bottom) - Math.max(box.top, top);
        if (seen > most) {
          most = seen;
          best = i;
        }
      }
      return best + 1;
    };
    const update = () => {
      current = showing();
      if (document.activeElement !== pageNo) pageNo.value = current;
    };
    window.addEventListener('scroll', update, { passive: true });
    // A scaled PDF scrolls within the content.
    content.addEventListener('scroll', update, { passive: true });
    update();
    const go = (n) => {
      n = Math.min(count, Math.max(1, n));
      pages[n - 1].scrollIntoView({ block: 'start' });
      pageNo.value = n;
      update();
    };
    bar.addEventListener('click', (event) => {
      const to = event.target.dataset && event.target.dataset.go;
      if (!to) return;
      go({ first: 1, prev: current - 1, next: current + 1, last: count }[to]);
    });
    pageNo.addEventListener('keydown', (event) => {
      if (event.key !== 'Enter') return;
      const n = parseInt(pageNo.value, 10);
      if (Number.isFinite(n)) go(n);
      pageNo.blur();
    });
    pageNo.addEventListener('blur', () => { pageNo.value = current; });

    // A search finds the text in every page, case aside, and marks each
    // match on its page; Enter moves to the next, Shift+Enter back.
    const find = bar.querySelector('#find');
    const found = bar.querySelector('#find-count');
    let query = '';
    let hits = [];
    let at = -1;
    const escape = (text) => text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    const search = async () => {
      query = find.value.trim();
      for (const hit of document.querySelectorAll('.canvas .hit')) hit.remove();
      hits = [];
      at = -1;
      if (!query) {
        found.textContent = '';
        return;
      }
      const asked = query;
      found.textContent = 'Searching…';
      const pattern = new RegExp(escape(query).replace(/\s+/g, '\\s+'), 'gi');
      for (let n = 1; n <= count; n++) {
        const text = await textOf(n);
        if (asked !== query) return;
        for (const match of text.str.matchAll(pattern)) {
          const start = match.index;
          const end = start + match[0].length;
          const boxes = [];
          for (const p of text.pieces) {
            if (p.end <= start || p.start >= end) continue;
            const length = p.end - p.start;
            const from = (Math.max(start, p.start) - p.start) / length;
            const to = (Math.min(end, p.end) - p.start) / length;
            const box = document.createElement('div');
            box.className = 'hit';
            box.style.left = (p.x + p.w * from) * 100 + '%';
            box.style.top = p.y * 100 + '%';
            box.style.width = p.w * (to - from) * 100 + '%';
            box.style.height = p.h * 100 + '%';
            pages[n - 1].append(box);
            boxes.push(box);
          }
          if (boxes.length) hits.push({ page: n, boxes });
        }
      }
      // The first match is the first one from the page shown on.
      const next = hits.findIndex((hit) => hit.page >= current);
      move(next < 0 ? 0 : next);
    };
    const move = (i) => {
      if (!hits.length) {
        found.textContent = 'No match';
        return;
      }
      if (at >= 0) for (const box of hits[at].boxes) box.classList.remove('current');
      at = (i + hits.length) % hits.length;
      for (const box of hits[at].boxes) box.classList.add('current');
      hits[at].boxes[0].scrollIntoView({ block: 'center' });
      found.textContent = (at + 1) + ' / ' + hits.length;
      update();
    };
    const step = (by) => {
      if (find.value.trim() !== query) search();
      else move(at + by);
    };
    find.addEventListener('keydown', (event) => {
      if (event.key !== 'Enter') return;
      event.preventDefault();
      step(event.shiftKey ? -1 : 1);
    });
    bar.querySelector('#find-next').addEventListener('click', () => step(1));
    bar.querySelector('#find-prev').addEventListener('click', () => step(-1));
    document.addEventListener('keydown', (event) => {
      if ((event.metaKey || event.ctrlKey) && event.key === 'f') {
        event.preventDefault();
        find.focus();
        find.select();
      }
    });
    return showing;
  }

  // A comment on a video or a sound is at the moment where it is paused.
  if (kind === 'media') {
    const media = document.getElementById('media');
    const pick = () => {
      if (!media.paused) return;
      selection = { time: Math.round(media.currentTime * 10) / 10 };
      compose();
    };
    media.addEventListener('pause', pick);
    media.addEventListener('seeked', pick);
  }

  if (kind === 'other') {
    selection = {};
    compose();
  }

  function clamp(v) {
    return Math.min(1, Math.max(0, v));
  }

  function round(values) {
    return values.map((v) => Math.round(v * 1000) / 1000);
  }

  // --- composing ---

  function compose() {
    let box = document.getElementById('composer');
    if (!box) {
      box = document.createElement('div');
      box.id = 'composer';
      box.innerHTML = '<div class="where"></div><textarea placeholder="Your comment"></textarea><div class="tools"><button class="save">Save</button><button class="cancel">Cancel</button></div>';
      list.parentNode.insertBefore(box, list);
      box.querySelector('.save').addEventListener('click', save);
      box.querySelector('.cancel').addEventListener('click', clearSelection);
      box.querySelector('textarea').addEventListener('keydown', (event) => {
        if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') save();
      });
    }
    box.querySelector('.where').textContent = 'Comment on ' + where(selection);
    box.querySelector('textarea').focus();
  }

  function clearSelection() {
    selection = kind === 'other' ? {} : null;
    const box = document.getElementById('composer');
    if (box && kind !== 'other') box.remove();
    if (box && kind === 'other') box.querySelector('textarea').value = '';
    unselect();
    render();
  }

  async function save() {
    const box = document.getElementById('composer');
    const body = box.querySelector('textarea').value.trim();
    if (!body || !selection) return;
    try {
      await call('POST', { anchor: selection, body });
      box.querySelector('textarea').value = '';
      clearSelection();
      await load();
    } catch (err) {
      say('saving failed: ' + err.message);
    }
  }

  // --- rendering ---

  function render() {
    list.innerHTML = '';
    for (const el of content.querySelectorAll('.has')) el.classList.remove('has');
    for (const mark of content.querySelectorAll('.mark')) mark.remove();
    for (const comment of comments) {
      const item = document.createElement('li');
      item.className = (comment.resolved ? 'resolved' : '') + (comment.file_sha256 !== fileSHA ? ' stale' : '');
      const whereEl = document.createElement('span');
      whereEl.className = 'where';
      whereEl.textContent = where(comment.anchor) + ' · ' + new Date(comment.at).toLocaleString();
      whereEl.addEventListener('click', () => reveal(comment.anchor));
      const bodyEl = document.createElement('div');
      bodyEl.className = 'body';
      bodyEl.textContent = comment.body;
      const tools = document.createElement('div');
      tools.className = 'tools';
      const resolved = document.createElement('label');
      const check = document.createElement('input');
      check.type = 'checkbox';
      check.checked = comment.resolved;
      check.addEventListener('change', () => change(comment.id, { resolved: check.checked }));
      resolved.append(check, ' resolved');
      const edit = document.createElement('button');
      edit.textContent = 'Edit';
      edit.addEventListener('click', () => {
        const text = prompt('Edit the comment', comment.body);
        if (text && text.trim()) change(comment.id, { body: text.trim() });
      });
      const del = document.createElement('button');
      del.textContent = 'Delete';
      del.addEventListener('click', () => {
        if (confirm('Delete this comment?')) change(comment.id, null);
      });
      tools.append(resolved, edit, del);
      item.append(whereEl, bodyEl, tools);
      list.append(item);
      mark(comment, canvasOf(comment.anchor));
    }
    if (selection && (selection.point || selection.rect) && canvasOf(selection)) {
      place(canvasOf(selection), selection, 'mark sel');
    }
    if (!comments.length) {
      const hint = document.createElement('p');
      hint.className = 'hint';
      hint.textContent = { text: 'Click a line number to comment on it; shift-click to extend the range.', markdown: 'Click a paragraph, heading or list item to comment on it, or a line number in the source.', image: 'Click a spot, or drag over an area, to comment on it.', pdf: 'Click a spot of a page, or drag over an area, to comment on it.', media: 'Pause where you want to comment; the comment is at that moment.', notebook: 'Click the label of a cell or an output to comment on it, or a line number of code or a paragraph of Markdown for a part of a cell.', other: 'Comment on the file as a whole.' }[kind];
      list.append(hint);
    }
  }

  function mark(comment, canvas) {
    const a = comment.anchor;
    const scope = scopeOf(a);
    if (!scope) return;
    if (a.output) {
      const label = scope.querySelector('.output[data-output="' + a.output + '"] > .label');
      if (label) label.classList.add('has');
    } else if (a.lines) {
      for (let n = a.lines[0]; n <= a.lines[1]; n++) {
        const r = row(scope, n);
        if (r) r.querySelector('.n').classList.add('has');
      }
      // The innermost blocks over the lines carry the mark, not the list
      // or quote that contains them as well.
      for (const block of blocksOver(scope, a.lines)) block.classList.add('has');
    } else if (a.cell) {
      scope.querySelector(':scope > .label').classList.add('has');
    } else if ((a.point || a.rect) && canvas) {
      place(canvas, a, 'mark' + (comment.resolved ? ' resolved' : ''));
    }
  }

  // The picture a spot or an area is on: the image, or the PDF's page.
  function canvasOf(anchor) {
    if (anchor.page) return content.querySelector('.canvas[data-page="' + anchor.page + '"]');
    return content.querySelector('.canvas');
  }

  function blocksOver(scope, lines) {
    const over = (block) => {
      const [from, to] = block.dataset.lines.split('-').map(Number);
      return from <= lines[1] && to >= lines[0] && !block.closest('.output');
    };
    return Array.from(scope.querySelectorAll('[data-lines]')).filter((block) =>
      over(block) && !Array.from(block.querySelectorAll('[data-lines]')).some(over));
  }

  function place(canvas, anchor, className) {
    const el = document.createElement('div');
    el.className = className;
    if (anchor.point) {
      el.classList.add('point');
      el.style.left = anchor.point[0] * 100 + '%';
      el.style.top = anchor.point[1] * 100 + '%';
    } else {
      el.style.left = anchor.rect[0] * 100 + '%';
      el.style.top = anchor.rect[1] * 100 + '%';
      el.style.width = anchor.rect[2] * 100 + '%';
      el.style.height = anchor.rect[3] * 100 + '%';
    }
    canvas.append(el);
  }

  function reveal(anchor) {
    for (const el of content.querySelectorAll('.focus')) el.classList.remove('focus');
    let target = null;
    const scope = scopeOf(anchor);
    if (!scope) return;
    if (anchor.output) {
      target = scope.querySelector('.output[data-output="' + anchor.output + '"]');
    } else if (anchor.lines) {
      const block = blocksOver(scope, anchor.lines)[0] || null;
      target = kind === 'markdown' && source.hidden ? block : row(scope, anchor.lines[0]) || block;
    } else if (anchor.cell) {
      target = scope;
    } else if (anchor.point || anchor.rect) {
      target = canvasOf(anchor);
    } else if (anchor.time !== undefined) {
      target = document.getElementById('media');
      target.pause();
      target.currentTime = anchor.time;
    }
    if (target) {
      target.classList.add('focus');
      target.scrollIntoView({ block: 'center', behavior: 'smooth' });
    }
  }

  async function change(id, patch) {
    try {
      await call(patch ? 'PATCH' : 'DELETE', Object.assign({ id }, patch || {}));
      await load();
    } catch (err) {
      say('the change failed: ' + err.message);
    }
  }

  load();
})();
