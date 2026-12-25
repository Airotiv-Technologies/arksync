/* =====================================================================
   ATLAS POÉTICO — UTILITÁRIOS PARTILHADOS
   ===================================================================== */
function $(s, r) { return (r || document).querySelector(s); }
function $$(s, r) { return Array.prototype.slice.call((r || document).querySelectorAll(s)); }
function clamp(v, a, b) { return Math.max(a, Math.min(b, v)); }

var __hooks = [];
function onScroll(fn) { __hooks.push(fn); fn(window.scrollY); }
(function () {
  var ticking = false;
  function frame() {
    var vh = window.innerHeight;
    $$('[data-speed]').forEach(function (el) {
      var host = el.closest('section, header, footer') || document.body;
      var r = host.getBoundingClientRect();
      var c = r.top + r.height / 2 - vh / 2;
      el.style.transform = 'translate3d(0,' + (c * -parseFloat(el.dataset.speed)).toFixed(1) + 'px,0)';
    });
    $$('[data-progress]').forEach(function (el) {
      var r = el.getBoundingClientRect();
      el.style.setProperty('--p', clamp((vh - r.top) / (vh + r.height), 0, 1).toFixed(3));
    });
    __hooks.forEach(function (fn) { fn(window.scrollY); });
    ticking = false;
  }
  window.addEventListener('scroll', function () { if (!ticking) { ticking = true; requestAnimationFrame(frame); } }, { passive: true });
  window.addEventListener('resize', frame);
  window.addEventListener('load', frame);
  frame();
})();

function observeReveal() {
  var els = $$('.reveal:not(.in)');
  if (!('IntersectionObserver' in window)) { els.forEach(function (e) { e.classList.add('in'); }); return; }
  var io = new IntersectionObserver(function (en) {
    en.forEach(function (e) { if (e.isIntersecting) { e.target.classList.add('in'); io.unobserve(e.target); } });
  }, { threshold: 0.15 });
  els.forEach(function (e) { io.observe(e); });
}
observeReveal();

function toast(msg) {
  var t = $('.toast');
  if (!t) { t = document.createElement('div'); t.className = 'toast'; document.body.appendChild(t); }
  t.textContent = msg; t.classList.add('show');
  clearTimeout(t._h); t._h = setTimeout(function () { t.classList.remove('show'); }, 2400);
}

function fitSelect(sel) {
  var s = document.createElement('span'), cs = getComputedStyle(sel);
  s.style.cssText = 'position:absolute;visibility:hidden;white-space:pre;font:' + cs.font + ';letter-spacing:' + cs.letterSpacing;
  s.textContent = sel.options[sel.selectedIndex] ? sel.options[sel.selectedIndex].text : '';
  document.body.appendChild(s); sel.style.width = (s.getBoundingClientRect().width + 10) + 'px'; s.remove();
}
$$('select.fit').forEach(function (sel) { sel.addEventListener('change', function () { fitSelect(sel); }); fitSelect(sel); });
window.addEventListener('load', function () { $$('select.fit').forEach(fitSelect); });
if (document.fonts && document.fonts.ready) document.fonts.ready.then(function () { $$('select.fit').forEach(fitSelect); });

/* ---------- Lógica deste site: a jornada do sync ---------- */
var STOPS = [
  { region: 'Step 01 · Handheld', title: 'Pull the card', badge: '~10s', desc: "Power down the R36S and slide the microSD card out of its slot.", meta: ['no tools needed'], art: ['#5a8299', 'eject'],
    detail: [['Power off', 'the handheld first'], ['Slide it out', 'gently, label up'], ['Set it aside', 'ready for the reader']] },
  { region: 'Step 02 · Reader', title: 'Insert the reader', badge: '~5s', desc: "Drop the card into any USB card reader plugged into your computer.", meta: ['any reader works'], art: ['#43667a', 'insert'],
    detail: [['Find EASYROMS', 'the card’s save partition'], ['Auto-detected', 'arksync finds it for you'], ['No drivers', 'nothing else to install']] },
  { region: 'Step 03 · Scan', title: 'Scan the library', badge: '~2s / 180 games', desc: "arksync walks every save on the card and matches it to a game on your RomM server.", meta: ['reads save headers'], art: ['#1c4c2f', 'scan'],
    detail: [['Reads headers', 'on every save file'], ['Matches by title', 'platform + game name'], ['Skips unknowns', 'never touches the rest']] },
  { region: 'Step 04 · Compare', title: 'Compare both sides', badge: 'timestamps, not guesses', desc: "Using RomM's own sync API, it figures out exactly what changed on each side.", meta: ['no blind overwrites'], art: ['#5a8299', 'compare'],
    detail: [['Pulls remote state', 'from your RomM server'], ['Reads local mtimes', 'from the card'], ['Flags real diffs', 'only what actually changed']] },
  { region: 'Step 05 · Decide', title: 'Resolve conflicts', badge: 'per-game choice', desc: "Only if a save changed on both sides does arksync stop and ask — never guesses.", meta: ['nothing auto-overwritten'], art: ['#d6492a', 'conflict'],
    detail: [['Shows both saves', 'with real timestamps'], ['You pick', 'per game, every time'], ['Nothing is lost', 'either way']] },
  { region: 'Step 06 · Safe', title: 'Backup, then write', badge: 'always, no opt-out', desc: "Before anything is overwritten, the previous version goes to a local backup folder first.", meta: ['old saves kept on disk'], art: ['#7aa374', 'vault'],
    detail: [['Backup first', 'written before anything else'], ['Then it syncs', 'the new save applies'], ['Card handed back', 'ready for the R36S']] }
];
function art(a) {
  var bg = a[0], k = a[1], s = '<svg viewBox="0 0 400 400"><rect width="400" height="400" fill="' + bg + '"/>';
  if (k === 'eject') s += '<rect x="130" y="150" width="140" height="190" rx="16" fill="#133822"/><rect x="155" y="120" width="90" height="70" rx="8" fill="#f7f3eb"/><path d="M165 60 L235 60 L245 80 L245 110 L155 110 L155 80Z" fill="#f7f3eb" opacity=".75"/>';
  if (k === 'insert') s += '<rect x="90" y="190" width="220" height="60" rx="8" fill="#133822"/><rect x="110" y="202" width="60" height="36" rx="4" fill="#f7f3eb" opacity=".3"/><rect x="175" y="120" width="36" height="110" rx="6" fill="#f7f3eb"/><rect x="183" y="128" width="8" height="18" fill="#133822"/><rect x="199" y="128" width="8" height="18" fill="#133822"/>';
  if (k === 'scan') s += '<rect x="90" y="120" width="220" height="160" rx="10" fill="#f7f3eb" opacity=".12"/><line x1="90" y1="160" x2="310" y2="160" stroke="#e8a838" stroke-width="5"/><line x1="90" y1="200" x2="310" y2="200" stroke="#f7f3eb" stroke-width="3" opacity=".5"/><line x1="90" y1="230" x2="310" y2="230" stroke="#f7f3eb" stroke-width="3" opacity=".5"/>';
  if (k === 'compare') s += '<circle cx="140" cy="200" r="70" fill="none" stroke="#f7f3eb" stroke-width="5"/><circle cx="260" cy="200" r="70" fill="none" stroke="#e8a838" stroke-width="5"/><line x1="200" y1="150" x2="200" y2="250" stroke="#f7f3eb" stroke-width="3" stroke-dasharray="4 8"/>';
  if (k === 'conflict') s += '<path d="M200 90 L240 160 L200 230 L160 160Z" fill="#f7f3eb"/><path d="M130 320 Q165 240 200 230" stroke="#f7f3eb" stroke-width="6" fill="none"/><path d="M270 320 Q235 240 200 230" stroke="#133822" stroke-width="6" fill="none"/>';
  if (k === 'vault') s += '<circle cx="200" cy="200" r="90" fill="none" stroke="#133822" stroke-width="10"/><circle cx="200" cy="200" r="60" fill="none" stroke="#f7f3eb" stroke-width="5"/><circle cx="200" cy="200" r="14" fill="#f7f3eb"/>';
  return s + '</svg>';
}

function renderStops() {
  $('#stops').innerHTML = STOPS.map(function (t, i) {
    return '<article class="stop' + (i % 2 ? ' right' : '') + '" style="animation-delay:' + i * 0.08 + 's">' +
      '<div class="medal">' + art(t.art) + '<span class="badge">' + t.badge + '</span></div>' +
      '<div><span class="region">' + t.region + '</span><h3>' + t.title + '</h3><p class="desc">' + t.desc + '</p>' +
      '<div class="meta"><span>' + t.meta[0] + '</span></div>' +
      '<button class="link toggle-days">see the detail ↓</button>' +
      '<div class="days">' + t.detail.map(function (d) { return '<div class="day"><b>' + d[0] + '</b><span>' + d[1] + '</span></div>'; }).join('') + '</div></div></article>';
  }).join('');
  requestAnimationFrame(drawTrail);
}
$('#stops').addEventListener('click', function (e) {
  var b = e.target.closest('.toggle-days'); if (!b) return;
  var s = b.closest('.stop'); s.classList.toggle('open');
  b.textContent = s.classList.contains('open') ? 'hide the detail ↑' : 'see the detail ↓';
  setTimeout(drawTrail, 650);
});
$('#search').addEventListener('submit', function (e) { e.preventDefault(); $('#trail').scrollIntoView({ behavior: 'smooth' }); });

/* ---------- O trilho: liga as medalhas e a SD card segue-o com o scroll ---------- */
var zone = $('#trail-zone'), path = $('#trail-path'), done = $('#trail-done'), walker = $('#walker'), total = 0;
function drawTrail() {
  var zr = zone.getBoundingClientRect(), pts = [[zr.width / 2, 0]];
  $$('.medal', zone).forEach(function (m) { var r = m.getBoundingClientRect(); pts.push([r.left - zr.left + r.width / 2, r.top - zr.top + r.height / 2]); });
  pts.push([zr.width / 2, zr.height]);
  var d = 'M' + pts[0][0] + ' ' + pts[0][1];
  for (var i = 1; i < pts.length; i++) {
    var a = pts[i - 1], b = pts[i], my = (a[1] + b[1]) / 2;
    d += ' C ' + a[0] + ' ' + my + ', ' + b[0] + ' ' + my + ', ' + b[0] + ' ' + b[1];
  }
  path.setAttribute('d', d); done.setAttribute('d', d);
  total = path.getTotalLength();
  moveWalker();
}
function moveWalker() {
  if (!total) return;
  var r = zone.getBoundingClientRect(), p = clamp((innerHeight * 0.55 - r.top) / r.height, 0, 1);
  var pt = path.getPointAtLength(p * total);
  walker.setAttribute('transform', 'translate(' + pt.x + ' ' + (pt.y - 30) + ')');
  done.style.clipPath = 'inset(0 0 ' + (100 - p * 100) + '% 0)';
}
onScroll(moveWalker);
window.addEventListener('resize', drawTrail);

/* ---------- O cartão continua a cair até à mão dele ---------- */
var flyer = document.createElement('div');
flyer.className = 'card-flyer';
flyer.innerHTML = '<svg viewBox="-10 -14 20 28" aria-hidden="true"><use href="#card" color="#d6492a"/></svg>';
document.body.appendChild(flyer);
var handCard = $('#hand-card'), flyStart = null, flyEnd = null, flyTop = 0, flySpan = 1;
function computeFlyPoints() {
  var medals = $$('.medal', zone); if (!medals.length || !handCard) return;
  var a = medals[medals.length - 1].getBoundingClientRect(), b = handCard.getBoundingClientRect();
  var sy = window.scrollY;
  flyStart = { x: a.left + a.width / 2, y: a.top + a.height / 2 + sy };
  flyEnd = { x: b.left + b.width / 2, y: b.top + b.height / 2 + sy };
  flyTop = flyStart.y - innerHeight * 0.5;
  flySpan = (flyEnd.y - innerHeight * 0.5) - flyTop || 1;
}
function updateFlyer() {
  if (!flyStart || !flyEnd) return;
  var t = clamp((window.scrollY - flyTop) / flySpan, 0, 1);
  var x = flyStart.x + (flyEnd.x - flyStart.x) * t;
  var y = flyStart.y + (flyEnd.y - flyStart.y) * t;
  flyer.style.transform = 'translate(' + x + 'px,' + y + 'px) translate(-50%,-50%) rotate(' + (t * 160 - 20) + 'deg)';
  flyer.style.opacity = Math.min(clamp(t / 0.06, 0, 1), clamp((0.94 - t) / 0.06, 0, 1));
  handCard.style.opacity = t > 0.93 ? 1 : 0;
}
onScroll(updateFlyer);
window.addEventListener('resize', computeFlyPoints);
window.addEventListener('load', computeFlyPoints);

/* ---------- Alforge: a tua biblioteca ---------- */
var ITEMS = ['Game Boy Advance', 'SNES', 'PS1', 'Mega Drive', 'N64', 'NDS', 'Game Boy Color', 'Arcade', 'PSP', 'Neo Geo'];
var got = {};
$('#items').innerHTML = ITEMS.map(function (it, i) {
  var a = i / ITEMS.length * Math.PI * 2 - Math.PI / 2, rx = 40, ry = 42;
  return '<button data-i="' + i + '" style="left:' + (50 + Math.cos(a) * rx) + '%;top:' + (50 + Math.sin(a) * ry) + '%">' + it + '</button>';
}).join('');
$('#items').addEventListener('click', function (e) {
  var b = e.target.closest('button'); if (!b) return;
  got[b.dataset.i] = !got[b.dataset.i]; b.classList.toggle('got', got[b.dataset.i]);
  var n = Object.keys(got).filter(function (k) { return got[k]; }).length, pct = Math.round(n / ITEMS.length * 100);
  $('#pct').textContent = pct + '%';
  var h = 250 * pct / 100, f = $('#pack-fill'); f.setAttribute('y', 320 - h); f.setAttribute('height', h);
  $('#pack-msg').textContent = pct === 100 ? 'Full library, fully synced.' : pct >= 50 ? 'Getting there.' : 'Good start.';
});

/* ---------- Qual é a minha instalação? (chat) ---------- */
var QS = [
  { q: 'Hey! First: do you want a window to click around in, or a terminal you can script?', a: [['A window, please', 'gui'], ['Terminal, always', 'cli']] },
  { q: 'Should it sync on its own, or only when you ask it to?', a: [['On its own', 'auto'], ['Only when I ask', 'manual']] },
  { q: 'Last one: which platform?', a: [['Linux / macOS', 'unix'], ['Windows', 'win']] }
];
var chat = $('#chat'), ans = [];
function say(html, me) { chat.insertAdjacentHTML('beforeend', '<div class="bubble' + (me ? ' me' : '') + '">' + html + '</div>'); }
function ask() {
  var old = $('.answers', chat); if (old) old.remove();
  if (ans.length < QS.length) {
    var Q = QS[ans.length]; say(Q.q);
    chat.insertAdjacentHTML('beforeend', '<div class="answers">' + Q.a.map(function (a) { return '<button data-v="' + a[1] + '">' + a[0] + '</button>'; }).join('') + '</div>');
    return;
  }
  var gui = ans[0] === 'gui', auto = ans[1] === 'auto', win = ans[2] === 'win';
  var install = win ? 'Download the zip from the releases page.' : 'curl -fsSL https://raw.githubusercontent.com/Airotiv-Technologies/arksync/main/get.sh | bash';
  var run = (win ? 'arksync.exe' : 'arksync') + ' ' + (gui ? 'gui' + (auto ? ' --minimized' : '') : 'sync' + (auto ? ' --quiet' : ' --dry-run'));
  var label = (gui ? 'GUI' : 'CLI') + ' · ' + (win ? 'Windows' : 'Linux/macOS') + (auto ? ' · automatic' : ' · on demand');
  say('Here’s your setup: <span style="color:#d6492a">' + label + '</span>.<div class="mini"><div class="snippet">' + install + (win ? '' : '\n') + (win ? '' : run) + '</div><div><small>' + (win ? 'then run: ' + run : 'installs and runs with one command') + '</small></div></div><div class="answers" style="justify-content:flex-start;margin-top:10px"><button id="q-redo">Start over</button></div>');
  $('#q-redo').onclick = function () { ans = []; chat.innerHTML = ''; ask(); };
}
chat.addEventListener('click', function (e) {
  var b = e.target.closest('.answers button[data-v]'); if (!b) return;
  say(b.textContent, true); ans.push(b.dataset.v); setTimeout(ask, 350);
});
ask();

renderStops();
window.addEventListener('load', drawTrail);
