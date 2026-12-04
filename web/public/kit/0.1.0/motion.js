/* Motion Kit 0.1.0
 * Declarative: data-mk="<effect> [<effect> …]" — picked up on DOMContentLoaded and by MotionKit.init(root).
 * Imperative:  MotionKit.toast / number / flip / shared / page / feedback / error / shake / open / close / explode.
 * Needs motion.css.
 */
(function () {
  'use strict';

  const root = document.documentElement;
  const reduced = matchMedia('(prefers-reduced-motion: reduce)').matches;
  const fine = matchMedia('(hover: hover) and (pointer: fine)').matches;
  const registry = {};

  const MK = window.MotionKit = {
    version: '0.1.0',
    reduced,
    register(name, init) { registry[name] = init; },
    init(scope) {
      (scope || document).querySelectorAll('[data-mk]').forEach(el => {
        const done = el.__mk || (el.__mk = {});
        el.getAttribute('data-mk').split(/\s+/).forEach(name => {
          if (registry[name] && !done[name]) { done[name] = true; registry[name](el); }
        });
      });
    }
  };

  // Token readers, so JS timing always matches motion.css.
  const dur = n => parseFloat(getComputedStyle(root).getPropertyValue('--mk-dur-' + n)) || 0;
  const ease = name => getComputedStyle(root).getPropertyValue('--mk-ease-' + name).trim() || 'ease';

  // Exponential follow: eases numbers toward a target every frame and stops when settled.
  function follower(apply, tau, init) {
    let cur = init.slice(), tgt = init.slice(), raf = 0, last = 0;
    function frame(now) {
      const k = 1 - Math.exp(-(now - last) / tau);
      last = now;
      let moving = false;
      for (let i = 0; i < cur.length; i++) {
        const d = tgt[i] - cur[i];
        if (Math.abs(d) > 0.01) { cur[i] += d * k; moving = true; } else cur[i] = tgt[i];
      }
      apply(cur);
      raf = moving ? requestAnimationFrame(frame) : 0;
    }
    const set = (...v) => { tgt = v; if (!raf) { last = performance.now(); raf = requestAnimationFrame(frame); } };
    set.jump = (...v) => { cur = v.slice(); tgt = v; apply(cur); };
    return set;
  }

  // Pointer position inside el as --mk-x / --mk-y (px); returns el's rect.
  function local(el, e) {
    const r = el.getBoundingClientRect();
    el.style.setProperty('--mk-x', e.clientX - r.left + 'px');
    el.style.setProperty('--mk-y', e.clientY - r.top + 'px');
    return r;
  }
  // --mk-on is 1 while the pointer is inside el.
  function track(el, onMove) {
    el.addEventListener('pointermove', onMove, { passive: true });
    el.addEventListener('pointerenter', () => el.style.setProperty('--mk-on', 1));
    el.addEventListener('pointerleave', () => el.style.setProperty('--mk-on', 0));
  }

  // @mk dropdown — add data-mk-hover to open on hover as well as click
  MK.register('dropdown', el => {
    const btn = el.querySelector('[data-mk-trigger]'), panel = el.querySelector('[data-mk-panel]');
    const hover = fine && el.hasAttribute('data-mk-hover');
    [...panel.children].forEach((c, i) => c.style.setProperty('--mk-i', i));
    const set = open => { el.toggleAttribute('data-open', open); btn.setAttribute('aria-expanded', open); };
    set(false);
    btn.addEventListener('click', () => set(hover || !el.hasAttribute('data-open')));
    panel.addEventListener('click', e => { if (e.target.closest('button, a')) set(false); });
    document.addEventListener('pointerdown', e => { if (!el.contains(e.target)) set(false); });
    el.addEventListener('keydown', e => { if (e.key === 'Escape') { set(false); btn.focus(); } });
    if (hover) {
      let timer;
      el.addEventListener('pointerenter', () => { clearTimeout(timer); set(true); });
      el.addEventListener('pointerleave', () => { timer = setTimeout(() => set(false), 150); });
    }
  });

  // @mk magnetic — options: data-mk-radius (px, default 90), data-mk-pull (0..1, default 0.35)
  MK.register('magnetic', el => {
    if (reduced || !fine) return;
    const radius = +el.dataset.mkRadius || 90, pull = +el.dataset.mkPull || 0.35;
    const set = follower(([x, y]) => { el.style.translate = x.toFixed(2) + 'px ' + y.toFixed(2) + 'px'; }, 90, [0, 0]);
    addEventListener('pointermove', e => {
      const r = el.getBoundingClientRect();
      const dx = e.clientX - (r.left + r.width / 2), dy = e.clientY - (r.top + r.height / 2);
      if (Math.hypot(dx, dy) < radius + Math.max(r.width, r.height) / 2) set(dx * pull, dy * pull); else set(0, 0);
    }, { passive: true });
    root.addEventListener('pointerleave', () => set(0, 0));
  });

  // @mk look — the element turns to face the pointer; 0deg points right
  MK.register('look', el => {
    if (reduced || !fine) return;
    let angle = 0;
    const set = follower(([a]) => { el.style.rotate = a.toFixed(1) + 'deg'; }, 80, [0]);
    addEventListener('pointermove', e => {
      const r = el.getBoundingClientRect();
      const a = Math.atan2(e.clientY - (r.top + r.height / 2), e.clientX - (r.left + r.width / 2)) * 180 / Math.PI;
      angle += ((a - angle) % 360 + 540) % 360 - 180; // shortest arc, so it never spins the long way round
      set(angle);
    }, { passive: true });
  });

  // @mk cursor — a dot and a trailing ring inside el; data-mk-cursor="label" on targets grows the ring
  MK.register('cursor', el => {
    if (reduced || !fine) return;
    const ring = document.createElement('i'), dot = document.createElement('i');
    ring.className = 'mk-cursor-ring'; dot.className = 'mk-cursor-dot';
    el.append(ring, dot);
    const follow = follower(([x, y]) => { ring.style.translate = x.toFixed(1) + 'px ' + y.toFixed(1) + 'px'; }, 70, [0, 0]);
    const at = e => { const r = el.getBoundingClientRect(); return [e.clientX - r.left, e.clientY - r.top]; };
    el.addEventListener('pointerenter', e => { follow.jump(...at(e)); el.setAttribute('data-mk-active', ''); });
    el.addEventListener('pointerleave', () => el.removeAttribute('data-mk-active'));
    el.addEventListener('pointermove', e => {
      const [x, y] = at(e);
      dot.style.translate = x + 'px ' + y + 'px';
      follow(x, y);
      const target = e.target.closest('[data-mk-cursor]');
      ring.toggleAttribute('data-hover', !!target);
      ring.textContent = target ? target.getAttribute('data-mk-cursor') : '';
    }, { passive: true });
  });

  // @mk pointer-bg
  MK.register('pointer-bg', el => track(el, e => local(el, e)));

  // @mk trail — a tapered line behind the pointer; points live 420 ms
  MK.register('trail', el => {
    if (reduced || !fine) return;
    const canvas = document.createElement('canvas');
    canvas.className = 'mk-trail';
    el.append(canvas);
    const ctx = canvas.getContext('2d'), life = 420;
    let pts = [], raf = 0, fresh = true;
    function draw(now) {
      const dpr = Math.min(devicePixelRatio || 1, 2), w = el.clientWidth, h = el.clientHeight;
      if (canvas.width !== Math.round(w * dpr) || canvas.height !== Math.round(h * dpr)) {
        canvas.width = Math.round(w * dpr); canvas.height = Math.round(h * dpr);
      }
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      ctx.clearRect(0, 0, w, h);
      pts = pts.filter(p => now - p.t < life);
      ctx.lineCap = 'round';
      ctx.strokeStyle = getComputedStyle(el).getPropertyValue('--mk-accent').trim();
      for (let i = 1; i < pts.length; i++) {
        if (pts[i].fresh) continue;
        const age = 1 - (now - pts[i].t) / life;
        ctx.globalAlpha = age;
        ctx.lineWidth = 1 + age * 7;
        ctx.beginPath(); ctx.moveTo(pts[i - 1].x, pts[i - 1].y); ctx.lineTo(pts[i].x, pts[i].y); ctx.stroke();
      }
      raf = pts.length ? requestAnimationFrame(draw) : 0;
    }
    el.addEventListener('pointerenter', () => { fresh = true; });
    el.addEventListener('pointermove', e => {
      const r = el.getBoundingClientRect();
      pts.push({ x: e.clientX - r.left, y: e.clientY - r.top, t: performance.now(), fresh });
      fresh = false;
      if (!raf) raf = requestAnimationFrame(draw);
    }, { passive: true });
  });

  // @mk tilt — option: data-mk-max (deg, default 10)
  MK.register('tilt', el => {
    if (reduced || !fine) return;
    const max = +el.dataset.mkMax || 10;
    const set = follower(([rx, ry]) => {
      el.style.setProperty('--mk-rx', rx.toFixed(2) + 'deg');
      el.style.setProperty('--mk-ry', ry.toFixed(2) + 'deg');
    }, 100, [0, 0]);
    track(el, e => {
      const r = local(el, e);
      set((0.5 - (e.clientY - r.top) / r.height) * 2 * max, ((e.clientX - r.left) / r.width - 0.5) * 2 * max);
    });
    el.addEventListener('pointerleave', () => set(0, 0));
  });

  // @mk spotlight — one light across a group; each data-mk-spot child gets its own local coordinates
  MK.register('spotlight', el => {
    const spots = [...el.querySelectorAll('[data-mk-spot]')];
    track(el, e => spots.forEach(s => local(s, e)));
  });

  // @mk carousel — data-mk-track holds the slides; optional data-mk-dots, data-mk-prev, data-mk-next
  MK.register('carousel', el => {
    const trackEl = el.querySelector('[data-mk-track]'), slides = [...trackEl.children];
    const dots = el.querySelector('[data-mk-dots]');
    let current = 0;
    const centre = s => s.offsetLeft + s.offsetWidth / 2;
    const go = i => trackEl.scrollTo({
      left: slides[(i + slides.length) % slides.length].offsetLeft, behavior: reduced ? 'auto' : 'smooth'
    });
    const btns = slides.map((s, i) => {
      const b = document.createElement('button');
      b.type = 'button';
      b.setAttribute('aria-label', (i + 1) + ' / ' + slides.length);
      b.addEventListener('click', () => go(i));
      if (dots) dots.append(b);
      return b;
    });
    function sync() {
      const mid = trackEl.scrollLeft + trackEl.clientWidth / 2;
      current = slides.reduce((best, s, i) => Math.abs(centre(s) - mid) < Math.abs(centre(slides[best]) - mid) ? i : best, 0);
      btns.forEach((b, i) => b.setAttribute('aria-current', i === current));
    }
    trackEl.addEventListener('scroll', sync, { passive: true });
    sync();
    el.querySelectorAll('[data-mk-prev], [data-mk-next]').forEach(b =>
      b.addEventListener('click', () => go(current + (b.hasAttribute('data-mk-next') ? 1 : -1))));
  });

  // @mk tabs — role="tablist" > role="tab"[aria-controls] and role="tabpanel"; a pill slides under the active tab
  MK.register('tabs', el => {
    const list = el.querySelector('[role="tablist"]'), tabs = [...list.querySelectorAll('[role="tab"]')];
    const panels = tabs.map(t => document.getElementById(t.getAttribute('aria-controls')));
    let current = Math.max(0, tabs.findIndex(t => t.getAttribute('aria-selected') === 'true'));
    function place() {
      list.style.setProperty('--mk-tab-x', tabs[current].offsetLeft + 'px');
      list.style.setProperty('--mk-tab-w', tabs[current].offsetWidth + 'px');
    }
    function select(i, focus) {
      el.style.setProperty('--mk-dir', i < current ? -1 : 1);
      current = i;
      tabs.forEach((t, j) => {
        t.setAttribute('aria-selected', j === i);
        t.tabIndex = j === i ? 0 : -1;
        panels[j].hidden = j !== i;
      });
      place();
      if (focus) tabs[i].focus();
    }
    tabs.forEach((t, i) => t.addEventListener('click', () => select(i)));
    list.addEventListener('keydown', e => {
      const d = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0;
      if (d) select((current + d + tabs.length) % tabs.length, true);
    });
    select(current);
    new ResizeObserver(place).observe(list);
    requestAnimationFrame(() => requestAnimationFrame(() => list.setAttribute('data-mk-ready', '')));
  });

  // @mk morph — toggles aria-pressed; motion.css turns the bars into the other icon
  MK.register('morph', el => {
    el.setAttribute('aria-pressed', el.getAttribute('aria-pressed') === 'true');
    el.addEventListener('click', () => el.setAttribute('aria-pressed', el.getAttribute('aria-pressed') !== 'true'));
  });

  // @mk ripple
  MK.register('ripple', el => {
    el.addEventListener('pointerdown', e => {
      const r = el.getBoundingClientRect(), x = e.clientX - r.left, y = e.clientY - r.top;
      const rad = Math.hypot(Math.max(x, r.width - x), Math.max(y, r.height - y));
      const s = document.createElement('span');
      s.className = 'mk-ripple';
      s.style.cssText = `left:${x - rad}px;top:${y - rad}px;width:${rad * 2}px;height:${rad * 2}px`;
      s.addEventListener('animationend', () => s.remove());
      el.append(s);
    });
  });

  // @mk feedback — busy while the promise is pending, then a drawn check (1.6 s) or a shake
  MK.feedback = (el, promise) => {
    if (!el.querySelector('.mk-status')) {
      el.insertAdjacentHTML('beforeend',
        '<span class="mk-status" aria-hidden="true"><svg viewBox="0 0 24 24"><path pathLength="1" d="M5 12.5l4.5 4.5L19 7.5"/></svg></span>');
    }
    el.style.setProperty('--mk-fb-color', getComputedStyle(el).color);
    el.dataset.state = 'busy';
    el.setAttribute('aria-busy', 'true');
    return promise.then(value => {
      el.dataset.state = 'done';
      el.removeAttribute('aria-busy');
      setTimeout(() => { delete el.dataset.state; }, 1600);
      return value;
    }, err => {
      delete el.dataset.state;
      el.removeAttribute('aria-busy');
      MK.shake(el);
      throw err;
    });
  };

  // @mk error
  MK.shake = el => {
    el.removeAttribute('data-mk-shake');
    void el.offsetWidth; // restart the animation when it is already running
    el.setAttribute('data-mk-shake', '');
    el.addEventListener('animationend', () => el.removeAttribute('data-mk-shake'), { once: true });
  };
  // message: a string marks the field invalid and shakes it; null or '' clears it.
  // The message element is the one the field names in aria-describedby and carries data-mk-error.
  MK.error = (field, message) => {
    const msg = document.getElementById(field.getAttribute('aria-describedby'));
    field.setAttribute('aria-invalid', !!message);
    if (msg) {
      if (message) msg.textContent = message;
      msg.toggleAttribute('data-open', !!message);
    }
    if (message) MK.shake(field);
  };

  // @mk number — digits roll to the new value; the caller formats the string (currency sign, separators)
  MK.number = (el, value) => {
    const chars = [...String(value)];
    el.setAttribute('role', 'img');
    el.setAttribute('aria-label', chars.join(''));
    if (!el.__mkNumber) { el.textContent = ''; el.__mkNumber = true; } // first run: drop the plain text
    // Existing columns stay in place so their transitions run; the string grows and shrinks on the left.
    while (el.children.length < chars.length) el.prepend(document.createElement('span'));
    while (el.children.length > chars.length) el.firstElementChild.remove();
    const targets = [];
    chars.forEach((ch, i) => {
      const node = el.children[i];
      if (ch >= '0' && ch <= '9') {
        if (!node.classList.contains('mk-digit')) {
          node.className = 'mk-digit';
          node.innerHTML = '<span>0\n1\n2\n3\n4\n5\n6\n7\n8\n9</span>';
        }
        targets.push([node.firstChild, ch]);
      } else {
        node.className = '';
        node.textContent = ch;
      }
    });
    void el.offsetWidth; // new columns start at 0, then roll
    targets.forEach(([col, n]) => col.style.setProperty('--mk-n', n));
  };
  MK.register('number', el => MK.number(el, el.textContent.trim()));

  // @mk flip — layout transition: children that moved slide from where they were, new children fade in
  MK.flip = (container, mutate, opt = {}) => {
    const before = new Map([...container.children].map(c => [c, c.getBoundingClientRect()]));
    mutate();
    if (reduced) return;
    const timing = { duration: opt.duration || dur(3), easing: opt.easing || ease('io') };
    [...container.children].forEach(c => {
      const a = before.get(c), b = c.getBoundingClientRect();
      if (!a) {
        if (opt.enter !== false) c.animate([{ opacity: 0, scale: 0.9 }, { opacity: 1, scale: 1 }], timing);
        return;
      }
      const dx = a.left - b.left, dy = a.top - b.top;
      if (dx || dy) c.animate([{ transform: `translate(${dx}px, ${dy}px)` }, { transform: 'none' }], timing);
    });
  };

  // @mk toast
  // shortcut: toasts sit under an open modal <dialog> (top layer); move the stack into the dialog if that is ever needed.
  let stack;
  MK.toast = (text, opt = {}) => {
    if (!stack) {
      stack = document.createElement('div');
      stack.className = 'mk-toasts';
      stack.setAttribute('role', 'status');
      document.body.append(stack);
    }
    const t = document.createElement('div');
    t.className = 'mk-toast';
    t.textContent = text;
    if (opt.type) t.dataset.type = opt.type;
    MK.flip(stack, () => stack.append(t), { enter: false });
    setTimeout(() => {
      t.setAttribute('data-leaving', '');
      setTimeout(() => MK.flip(stack, () => t.remove()), dur(2));
    }, opt.duration || 2400);
  };

  // @mk shared, page — View Transitions; without the API (or under reduced motion) the update just applies
  MK.transition = update => {
    if (reduced || !document.startViewTransition) { update(); return Promise.resolve(); }
    return document.startViewTransition(update).finished;
  };
  // `from` is on screen now; `update` swaps the DOM so that `to` is on screen instead.
  MK.shared = (from, to, update) => {
    from.style.viewTransitionName = 'mk-shared';
    return MK.transition(() => {
      from.style.viewTransitionName = '';
      update();
      to.style.viewTransitionName = 'mk-shared';
    }).finally(() => { to.style.viewTransitionName = ''; });
  };
  // `container` stays; `update` replaces what is inside it. { back: true } reverses the direction.
  MK.page = (container, update, opt = {}) => {
    container.style.viewTransitionName = 'mk-page';
    root.dataset.mkVt = 'page';
    root.style.setProperty('--mk-dir', opt.back ? -1 : 1);
    return MK.transition(update).finally(() => {
      container.style.viewTransitionName = '';
      delete root.dataset.mkVt;
    });
  };

  // @mk drawer, modal
  MK.open = dialog => {
    dialog.showModal();
    void dialog.offsetWidth; // let the closed style paint first
    dialog.setAttribute('data-open', '');
  };
  MK.close = dialog => {
    if (!dialog.hasAttribute('data-open')) return;
    dialog.removeAttribute('data-open');
    setTimeout(() => dialog.close(), dur(2)); // the leave transition lasts --mk-dur-2
  };
  document.addEventListener('click', e => {
    const opener = e.target.closest('[data-mk-open]'), closer = e.target.closest('[data-mk-close]');
    if (opener) MK.open(document.querySelector(opener.getAttribute('data-mk-open')));
    else if (closer) MK.close(closer.closest('dialog'));
    else if (e.target.matches('dialog[data-mk]')) MK.close(e.target); // a click on the backdrop
  });
  document.addEventListener('cancel', e => { // Esc
    if (e.target.matches('dialog[data-mk]')) { e.preventDefault(); MK.close(e.target); }
  }, true);

  // @mk accordion — data-mk-group="name" makes a set exclusive
  MK.register('accordion', el => {
    const btn = el.querySelector('[data-mk-trigger]');
    const set = (item, open) => {
      item.toggleAttribute('data-open', open);
      item.querySelector('[data-mk-trigger]').setAttribute('aria-expanded', open);
    };
    set(el, el.hasAttribute('data-open'));
    btn.addEventListener('click', () => {
      const open = !el.hasAttribute('data-open'), group = el.dataset.mkGroup;
      if (open && group) {
        document.querySelectorAll(`[data-mk~="accordion"][data-mk-group="${group}"][data-open]`).forEach(o => set(o, false));
      }
      set(el, open);
    });
  });

  // @mk explode — data-mk-for="<layer index>" on a legend item lights that layer
  MK.register('explode', el => {
    const layers = [...el.querySelectorAll('[data-mk-layer]')];
    layers.forEach((l, i) => l.style.setProperty('--mk-i', i));
    el.querySelectorAll('[data-mk-for]').forEach(key => {
      const lit = on => {
        el.toggleAttribute('data-focus', on);
        layers[+key.dataset.mkFor].toggleAttribute('data-lit', on);
      };
      key.addEventListener('pointerenter', () => lit(true));
      key.addEventListener('pointerleave', () => lit(false));
      key.addEventListener('focus', () => lit(true));
      key.addEventListener('blur', () => lit(false));
    });
  });
  // t: true / false plays the staggered spring; a number 0..1 sets a live value (slider, scroll progress).
  MK.explode = (el, t) => {
    const live = typeof t === 'number';
    el.toggleAttribute('data-live', live);
    if (live) el.style.setProperty('--mk-explode', t);
    else { el.style.removeProperty('--mk-explode'); el.toggleAttribute('data-open', t); }
  };

  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', () => MK.init());
  else MK.init();
})();
