// Ramplio 介紹頁:雙語切換、預錄容量探測重播、安裝分頁與一鍵複製。
// 嚴格 CSP(script-src 'self'、無 unsafe-inline/eval)下運作:不用任何解析 HTML 字串的 API,文字一律 textContent;
// 不寫 Cookie/Storage、不發任何網路請求。
(function () {
  'use strict';

  // ── 字典:HTML 的 data-i18n 與這裡一一對應(守門測試會檢查兩種語言都有) ──
  const I18N = {
    en: {
      'doc.title': 'Ramplio — How many users can your service handle?',
      'nav.install': 'Install',
      'nav.features': 'Features',
      'lang.aria': 'Switch to Traditional Chinese',
      'lang.switch': '中文',
      'hero.title': 'How many users can your service handle?',
      'hero.sub': 'Give Ramplio a URL. It ramps up the load step by step, finds where your service starts to struggle, and tells you the safe limit in plain words — all from your own machine.',
      'replay.title': 'Capacity discovery, replayed',
      'replay.badge': 'Pre-recorded demo data',
      'replay.tiles': 'Live probe readings',
      'tile.rate': 'Request rate',
      'unit.rps': 'req/s',
      'tile.p99': 'p99 latency',
      'tile.err': 'Error rate',
      'tile.status': 'Status',
      'chart.aria': 'p99 latency at each request rate, log scale',
      'chart.warn': 'warn: p99 > 2s',
      'chart.fail': 'fail: p99 > 3s',
      'chart.x': 'requests per second',
      'status.probing': 'Probing…',
      'status.pass': 'Pass',
      'status.warn': 'Warn',
      'status.fail': 'Fail',
      'log.rate': '{n} req/s',
      'verdict.title': 'Capacity report',
      'verdict.safe': 'Safe limit',
      'verdict.break': 'Breaking point',
      'verdict.safeValue': 'about {n} requests per second',
      'verdict.breakValue': 'about {n} requests per second',
      'verdict.plain': 'Your service handles about {n} requests per second steadily. Beyond that, responses slow down past 2s.',
      'btn.pause': 'Pause',
      'btn.play': 'Play',
      'btn.replay': 'Replay',
      'install.title': 'Install in 30 seconds',
      'install.sub': 'A single binary. Runs on your machine; nothing is sent anywhere.',
      'install.tabs': 'Install methods',
      'install.download': 'Download',
      'copy.aria': 'Copy command',
      'copy.label': 'Copy',
      'copy.done': 'Copied',
      'copy.status': 'Command copied to clipboard.',
      'copy.manual': 'Command selected — press Ctrl+C (⌘C on Mac) to copy.',
      'install.brew.note': 'Coming soon: the Homebrew tap is not live yet. Use Docker, Go or a prebuilt binary for now.',
      'install.docker.note': 'linux/amd64 and linux/arm64. Inside the container, localhost is the container itself — use host.docker.internal to reach your machine.',
      'install.go.note': 'Requires Go 1.25 or later.',
      'install.dl.note': 'Prebuilt binaries for macOS (arm64/amd64), Linux (amd64/arm64) and Windows (amd64). Unzip and run — no dependencies.',
      'install.dl.link': 'Open GitHub Releases',
      'features.title': 'Why Ramplio',
      'f1.title': 'Capacity in plain words',
      'f1.body': 'Not a wall of percentiles: Ramplio tells you the safe limit, the breaking point and what it means for your users.',
      'f2.title': 'Numbers you can verify',
      'f2.body': 'ramplio verify injects a known latency distribution and checks the measurement against it. If Ramplio is off, it fails — put it in CI.',
      'f3.title': '100% local, zero telemetry',
      'f3.body': 'The CLI, the live dashboard and the HTML reports run on your machine and load nothing from the internet. No accounts, no analytics.',
      'f4.title': 'Beyond plain HTTP',
      'f4.body': 'SSE time-to-first-token, WebSocket sessions, HAR and cURL import, baseline comparison, and trace-based bottleneck attribution.',
      'footer.title': 'Open source, MIT licensed',
      'footer.sub': 'Star the repo, file an issue, or sponsor the work to keep Ramplio free and ad-free.',
      'footer.repo': 'View on GitHub',
      'footer.sponsor': 'Sponsor',
      'footer.note': 'This page sets no cookies, runs no analytics and loads nothing from other sites.'
    },
    'zh-TW': {
      'doc.title': 'Ramplio — 你的服務撐得住多少人？',
      'nav.install': '安裝',
      'nav.features': '特色',
      'lang.aria': '切換為英文',
      'lang.switch': 'English',
      'hero.title': '你的服務撐得住多少人？',
      'hero.sub': '給 Ramplio 一個網址，它會逐步加壓、找出服務開始吃力的地方，再用白話告訴你安全上限。全程在你自己的電腦上跑。',
      'replay.title': '容量探測重播',
      'replay.badge': '預錄示範資料',
      'replay.tiles': '探測即時數值',
      'tile.rate': '請求速率',
      'unit.rps': '次/秒',
      'tile.p99': 'p99 延遲',
      'tile.err': '錯誤率',
      'tile.status': '判定',
      'chart.aria': '各請求速率下的 p99 延遲（對數座標）',
      'chart.warn': '警告：p99 > 2 秒',
      'chart.fail': '失敗：p99 > 3 秒',
      'chart.x': '每秒請求數',
      'status.probing': '探測中…',
      'status.pass': '通過',
      'status.warn': '警告',
      'status.fail': '失敗',
      'log.rate': '每秒 {n} 次',
      'verdict.title': '容量報告',
      'verdict.safe': '安全上限',
      'verdict.break': '臨界點',
      'verdict.safeValue': '每秒約 {n} 個請求',
      'verdict.breakValue': '每秒約 {n} 個請求',
      'verdict.plain': '你的服務每秒約能穩定處理 {n} 個請求。超過後回應時間會拉長到 2 秒以上。',
      'btn.pause': '暫停',
      'btn.play': '播放',
      'btn.replay': '重播',
      'install.title': '30 秒裝好',
      'install.sub': '單一執行檔，在你的電腦上執行，不會把任何資料送出去。',
      'install.tabs': '安裝方式',
      'install.download': '直接下載',
      'copy.aria': '複製指令',
      'copy.label': '複製',
      'copy.done': '已複製',
      'copy.status': '指令已複製到剪貼簿。',
      'copy.manual': '已選取指令，請按 Ctrl+C（Mac 為 ⌘C）複製。',
      'install.brew.note': '即將推出：Homebrew tap 尚未上線，目前請改用 Docker、Go 或直接下載執行檔。',
      'install.docker.note': '支援 linux/amd64 與 linux/arm64。容器裡的 localhost 是容器自己，要測你電腦上的服務請用 host.docker.internal。',
      'install.go.note': '需要 Go 1.25 以上。',
      'install.dl.note': '提供 macOS（arm64/amd64）、Linux（amd64/arm64）與 Windows（amd64）的執行檔，解壓即用，不需要任何相依套件。',
      'install.dl.link': '前往 GitHub Releases',
      'features.title': '為什麼用 Ramplio',
      'f1.title': '白話的容量答案',
      'f1.body': '不是一整牆百分位數：Ramplio 直接告訴你安全上限、臨界點，以及這對使用者代表什麼。',
      'f2.title': '數字可以自己驗證',
      'f2.body': 'ramplio verify 會注入已知的延遲分佈，拿量測結果跟它比對。量不準就失敗，可以直接放進 CI。',
      'f3.title': '100% 本地執行、零遙測',
      'f3.body': 'CLI、即時儀表板與 HTML 報告都在你的電腦上執行，不從網路載入任何東西。不用註冊帳號，也沒有分析追蹤。',
      'f4.title': '不只是 HTTP',
      'f4.body': '支援 SSE 首個 token 時間（TTFT）、WebSocket 連線、HAR 與 cURL 匯入、基準比較，以及用 trace 找出瓶頸環節。',
      'footer.title': '開源，MIT 授權',
      'footer.sub': '給 repo 一顆星、回報問題，或贊助開發，讓 Ramplio 維持免費、沒有廣告。',
      'footer.repo': '前往 GitHub',
      'footer.sponsor': '贊助',
      'footer.note': '這個頁面不寫 Cookie、不做分析追蹤，也不從其他網站載入任何東西。'
    }
  };

  // ── 預錄的探測資料(示範用)。判定規則與 internal/discover 的 classify 相同 ──
  const PROBES = [
    { rps: 5, p99: 36, err: 0 },
    { rps: 10, p99: 39, err: 0 },
    { rps: 20, p99: 47, err: 0 },
    { rps: 40, p99: 82, err: 0 },
    { rps: 75, p99: 2380, err: 1.2 },
    { rps: 125, p99: 4150, err: 5.6 }
  ];
  const TOLERANCE_MS = 2000; // ramplio discover 預設 --tolerance 2s
  const PROBE_MS = 1400; // 每個等級的播放時間
  const MAX_FRAME_MS = 100; // 分頁切走再回來時,避免一次跳過好幾個等級

  // 圖表座標:y 為對數刻度,10ms 在 y=200、10s 在 y=20(每個十倍 60px)
  const CHART = { x0: 96, xStep: 100, yBottom: 200, pxPerDecade: 60, minMs: 10 };

  function classify(p99, err) {
    if (p99 > TOLERANCE_MS * 1.5 || err >= 3) return 'fail';
    if (p99 > TOLERANCE_MS || err >= 1) return 'warn';
    return 'pass';
  }

  // 與 discover.Prober.Run 相同:遇到第一個失敗就停,安全上限取最後一個通過的等級。
  const RUN = (function () {
    const probes = [];
    let safe = 0;
    let breaking = 0;
    for (const p of PROBES) {
      const status = classify(p.p99, p.err);
      probes.push(Object.freeze({ rps: p.rps, p99: p.p99, err: p.err, status: status }));
      if (status === 'pass') safe = p.rps;
      if (status === 'fail') { breaking = p.rps; break; }
    }
    return Object.freeze({ probes: Object.freeze(probes), safe: safe, breaking: breaking });
  })();

  const $ = function (id) { return document.getElementById(id); };
  const SVG_NS = 'http://www.w3.org/2000/svg';

  let lang = 'en';

  function t(key, n) {
    const value = I18N[lang][key];
    return n === undefined ? value : value.replace('{n}', String(n));
  }

  function xOf(i) { return CHART.x0 + i * CHART.xStep; }
  function yOf(ms) {
    const clamped = Math.max(ms, CHART.minMs);
    return CHART.yBottom - CHART.pxPerDecade * (Math.log10(clamped) - Math.log10(CHART.minMs));
  }
  function fmtMs(ms) { return ms < 1000 ? Math.round(ms) + 'ms' : (ms / 1000).toFixed(2) + 's'; }
  function fmtPct(v) { return v.toFixed(1) + '%'; }

  // ── 語言 ───────────────────────────────────────────────
  function applyLang(next) {
    lang = next;
    document.documentElement.lang = lang;
    document.title = t('doc.title');
    document.querySelectorAll('[data-i18n]').forEach(function (el) {
      el.textContent = t(el.dataset.i18n);
    });
    document.querySelectorAll('[data-i18n-aria]').forEach(function (el) {
      el.setAttribute('aria-label', t(el.dataset.i18nAria));
    });
    replay.render();
    updatePlayButton();
  }

  function initialLang() {
    const requested = (new URLSearchParams(window.location.search).get('lang') || '').toLowerCase();
    return requested === 'zh-tw' || requested === 'zh' ? 'zh-TW' : 'en';
  }

  // ── 重播 ───────────────────────────────────────────────
  const replay = (function () {
    const totalMs = RUN.probes.length * PROBE_MS;
    const reduceMotion = window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    let elapsed = 0;
    let playing = false;
    let lastFrame = 0;
    let rafId = 0; // 只允許一個動畫迴圈,重播/暫停時取消前一個
    let rendered = -1; // 已畫進圖表與紀錄的探測數
    let logLang = ''; // 探測紀錄目前的語言;只在換語言時整批重寫,避免 aria-live 每幀重念

    function buildAxis() {
      const axis = $('axis-x');
      RUN.probes.forEach(function (p, i) {
        const label = document.createElementNS(SVG_NS, 'text');
        label.setAttribute('x', String(xOf(i)));
        label.setAttribute('y', '222');
        label.textContent = String(p.rps);
        axis.appendChild(label);
      });
    }

    function committedCount() { return Math.min(Math.floor(elapsed / PROBE_MS), RUN.probes.length); }
    function isFinished() { return elapsed >= totalMs; }

    function resetDrawing() {
      $('chart-points').replaceChildren();
      $('probe-log').replaceChildren();
      $('chart-line').setAttribute('points', '');
      rendered = 0;
    }

    function addProbe(i) {
      const p = RUN.probes[i];
      const dot = document.createElementNS(SVG_NS, 'circle');
      dot.setAttribute('cx', String(xOf(i)));
      dot.setAttribute('cy', String(yOf(p.p99)));
      dot.setAttribute('r', '5');
      dot.setAttribute('class', 'point ' + p.status);
      $('chart-points').appendChild(dot);

      const li = document.createElement('li');
      li.className = p.status;
      const rate = document.createElement('span');
      rate.className = 'log-rate';
      const status = document.createElement('span');
      status.className = 'log-status';
      li.append(rate, status);
      labelLogItem(li, i);
      $('probe-log').appendChild(li);
    }

    function labelLogItem(li, i) {
      const p = RUN.probes[i];
      li.children[0].textContent = t('log.rate', p.rps);
      li.children[1].textContent = t('status.' + p.status);
    }

    function linePoints(count, cursor) {
      const pts = [];
      for (let i = 0; i < count; i++) pts.push(xOf(i) + ',' + yOf(RUN.probes[i].p99).toFixed(1));
      if (cursor) pts.push(cursor.x + ',' + cursor.y.toFixed(1));
      return pts.join(' ');
    }

    function setTiles(rps, p99, err, status) {
      $('v-rate').textContent = String(rps);
      $('v-p99').textContent = p99 === null ? '—' : fmtMs(p99);
      $('v-err').textContent = err === null ? '—' : fmtPct(err);
      const st = $('v-status');
      st.dataset.status = status;
      st.textContent = status === 'idle' ? '—' : t('status.' + status);
    }

    // 依 elapsed 畫出目前畫面;語言切換時也會重畫,確保動態文字跟著換。
    function render() {
      const done = committedCount();
      if (done < rendered) resetDrawing();
      if (rendered < 0) resetDrawing();
      while (rendered < done) addProbe(rendered++);

      if (logLang !== lang) {
        $('probe-log').querySelectorAll('li').forEach(labelLogItem);
        logLang = lang;
      }

      const cursorEl = $('chart-cursor');
      if (isFinished()) {
        const last = RUN.probes[RUN.probes.length - 1];
        setTiles(last.rps, last.p99, last.err, last.status);
        $('chart-line').setAttribute('points', linePoints(done));
        cursorEl.setAttribute('cx', '-10');
        cursorEl.setAttribute('cy', '-10');
        showVerdict();
        return;
      }

      $('verdict').hidden = true;
      const p = RUN.probes[done];
      const prev = done > 0 ? RUN.probes[done - 1] : { p99: p.p99 * 0.8, err: 0 };
      const phase = (elapsed - done * PROBE_MS) / PROBE_MS;
      const eased = 1 - Math.pow(1 - phase, 3);
      const p99 = prev.p99 + (p.p99 - prev.p99) * eased;
      const err = prev.err + (p.err - prev.err) * eased;
      const cursor = { x: xOf(done), y: yOf(p99) };
      setTiles(p.rps, p99, err, 'probing');
      $('chart-line').setAttribute('points', linePoints(done, cursor));
      cursorEl.setAttribute('cx', String(cursor.x));
      cursorEl.setAttribute('cy', cursor.y.toFixed(1));
    }

    function showVerdict() {
      $('verdict-safe').textContent = t('verdict.safeValue', RUN.safe);
      $('verdict-break').textContent = t('verdict.breakValue', RUN.breaking);
      $('verdict-plain').textContent = t('verdict.plain', RUN.safe);
      $('verdict').hidden = false;
    }

    function frame(now) {
      if (!playing) return;
      // rAF 的時間戳是該幀開始時間,可能早於 play() 時記下的 performance.now():差值不得為負
      elapsed = Math.min(totalMs, elapsed + Math.min(Math.max(0, now - lastFrame), MAX_FRAME_MS));
      lastFrame = now;
      render();
      if (isFinished()) {
        playing = false;
        updatePlayButton();
        return;
      }
      rafId = window.requestAnimationFrame(frame);
    }

    function stopLoop() {
      playing = false;
      window.cancelAnimationFrame(rafId);
    }

    function play() {
      if (isFinished()) return;
      if (reduceMotion) {
        elapsed = totalMs;
        render();
        updatePlayButton();
        return;
      }
      stopLoop();
      playing = true;
      lastFrame = performance.now();
      updatePlayButton();
      rafId = window.requestAnimationFrame(frame);
    }

    function pause() {
      stopLoop();
      updatePlayButton();
    }

    function restart() {
      stopLoop();
      elapsed = 0;
      resetDrawing();
      render();
      play();
    }

    return {
      init: function () { buildAxis(); render(); },
      render: render,
      play: play,
      pause: pause,
      restart: restart,
      isPlaying: function () { return playing; },
      isFinished: isFinished
    };
  })();

  function updatePlayButton() {
    const btn = $('btn-play');
    const playing = replay.isPlaying();
    btn.disabled = replay.isFinished();
    // SVG 元素沒有 hidden 這個 IDL 屬性,要直接切換 DOM 屬性
    btn.querySelector('.icon-pause').toggleAttribute('hidden', !playing);
    btn.querySelector('.icon-play').toggleAttribute('hidden', playing);
    $('btn-play-label').textContent = t(playing ? 'btn.pause' : 'btn.play');
  }

  // ── 安裝分頁(WAI-ARIA tabs:方向鍵、Home/End) ──────────
  function initTabs() {
    const tabs = Array.from(document.querySelectorAll('[role="tab"]'));
    function select(tab, focus) {
      tabs.forEach(function (other) {
        const selected = other === tab;
        other.setAttribute('aria-selected', String(selected));
        other.tabIndex = selected ? 0 : -1;
        $(other.getAttribute('aria-controls')).hidden = !selected;
      });
      if (focus) tab.focus();
    }
    tabs.forEach(function (tab, i) {
      tab.addEventListener('click', function () { select(tab, false); });
      tab.addEventListener('keydown', function (e) {
        const moves = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: tabs.length - 1 };
        if (!(e.key in moves)) return;
        e.preventDefault();
        select(tabs[(moves[e.key] + tabs.length) % tabs.length], true);
      });
    });
  }

  // ── 一鍵複製:Clipboard API 不可用時(非安全來源)改為選取文字 ──
  const COPY_FEEDBACK_MS = 2000;

  function selectText(el) {
    const range = document.createRange();
    range.selectNodeContents(el);
    const sel = window.getSelection();
    sel.removeAllRanges();
    sel.addRange(range);
  }

  function initCopy() {
    const status = $('copy-status');
    document.querySelectorAll('.copy').forEach(function (btn) {
      const code = btn.parentElement.querySelector('code');
      const label = btn.querySelector('.copy-label');
      btn.addEventListener('click', function () {
        const text = code.textContent;
        const done = function () {
          btn.classList.add('is-copied');
          label.textContent = t('copy.done');
          status.textContent = t('copy.status');
          window.setTimeout(function () {
            btn.classList.remove('is-copied');
            label.textContent = t('copy.label');
            status.textContent = '';
          }, COPY_FEEDBACK_MS);
        };
        const manual = function () {
          selectText(code);
          status.textContent = t('copy.manual');
        };
        if (navigator.clipboard && window.isSecureContext) {
          navigator.clipboard.writeText(text).then(done, manual);
        } else {
          manual();
        }
      });
    });
  }

  // ── 啟動 ───────────────────────────────────────────────
  replay.init();
  initTabs();
  initCopy();
  $('btn-play').addEventListener('click', function () {
    if (replay.isPlaying()) replay.pause(); else replay.play();
  });
  $('btn-replay').addEventListener('click', function () { replay.restart(); });
  $('lang-toggle').addEventListener('click', function () {
    applyLang(lang === 'en' ? 'zh-TW' : 'en');
  });
  applyLang(initialLang());
  replay.play();
})();
