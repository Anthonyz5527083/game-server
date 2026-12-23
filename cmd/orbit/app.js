'use strict';
const $ = (id) => document.getElementById(id),
  show = (id, on) => ($(id).hidden = !on);
const put = (id, s) => ($(id).textContent = s),
  num = (d, n = 3) => Number(d).toFixed(n);
const colors = [
  '#c1f67c',
  '#ff916e',
  '#7acfff',
  '#c5a3ff',
  '#ffce68',
  '#6ce4d1',
  '#ff93cb',
  '#d9e2ea',
];
const dist = (p, t) => Math.hypot(p[0] - t[0], p[1] - t[1]);
const mode = {
  ready: '准备',
  apply: '应用方向',
  resume: '恢复输入',
  hold: '保持方向',
  stop: '强制停步',
  idle: '等待输入',
};
const decision = {
  ready: '准备期',
  applied: '已采用',
  stale: '旧序号 · 忽略',
  replaced: '同帧覆盖',
  expired: '席位超时',
  leave: '主动退出',
  ended: '已结束',
  'timeout-stop': '超时停步',
};
const reason = { goal: '达到 5 分', time: '时间到', disconnect: '断联超时', leave: '主动退出' };
const hit = (h) => ['未得分', 'P1 +1', 'P2 +1', '双方 +1'][h];
const score = (f) => f.Score.join(' ∶ ');
function elem(parent, tag, txt, cls) {
  const node = document.createElement(tag);
  node.textContent = txt;
  if (cls) node.className = cls;
  parent.append(node);
  return node;
}
function warn(s = '') {
  put('notice', s);
  show('notice', !!s);
}
function download(blob, name) {
  const a = document.createElement('a');
  a.href = URL.createObjectURL(blob);
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 2000);
}
async function request(path, payload, key = '') {
  const opt = payload
    ? {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-Seat-Key': key },
        body: typeof payload === 'string' ? payload : JSON.stringify(payload),
      }
    : {};
  const r = await fetch(path, opt);
  if (!r.ok) {
    let msg = await r.text();
    try {
      msg = JSON.parse(msg);
    } catch {}
    throw Error(msg || '请求失败 ' + r.status);
  }
  return path.startsWith('/download') ? r.blob() : r.json();
}
let data,
  duel,
  frames = [],
  at = 0,
  events = [],
  wide = false,
  alternate = false,
  playing = null,
  rate = 1,
  screen = 'review',
  nativeRows = [],
  meta;
let playSession = null,
  live = null,
  dest = null,
  freeze = 0,
  exiting = false,
  seq = 0,
  busy = false,
  keys = new Set(),
  project;
function onScreen(id) {
  if (playSession && id !== 'match') {
    warn('请先结束本局。');
    return false;
  }
  pause();
  warn();
  screen = id;
  for (const [k, v] of [
    ['review', 'inspect'],
    ['library', 'history'],
    ['match', 'lobby'],
  ]) {
    show(k, k === id);
    $(v).classList.toggle('selected', k === id);
  }
  return true;
}
function arena(c, arr, index, overview, ghost, game = false) {
  const f = arr[index],
    target = f.Target,
    players = f.Pos;
  const w = c.clientWidth,
    h = c.clientHeight;
  if (!w || !h) return;
  const dpr = Math.min(2, devicePixelRatio || 1);
  if (c.width !== Math.round(w * dpr) || c.height !== Math.round(h * dpr)) {
    c.width = Math.round(w * dpr);
    c.height = Math.round(h * dpr);
  }
  const ctx = c.getContext('2d');
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  const origin = overview ? [57, 53] : target || players[0];
  let [ox, oy] = origin;
  let sx = overview ? 11 : 2.25,
    sy = overview ? 10 : 1.95;
  for (const pt of [...players, ...(target ? [target] : [])]) {
    sx = Math.max(sx, Math.abs(pt[0] - ox) + (overview ? 1.5 : 0.43));
    sy = Math.max(sy, Math.abs(pt[1] - oy) + (overview ? 1.5 : 0.48));
  }
  if (!overview && target) {
    const xs = players.map((p) => p[0]),
      ys = players.map((p) => p[1]);
    ox = (Math.max(target[0] + 1.25, ...xs) + Math.min(target[0] - 1.25, ...xs)) / 2;
    oy = (Math.max(target[1] + 1.25, ...ys) + Math.min(target[1] - 1.25, ...ys)) / 2;
    sx = Math.max(1.85, Math.abs(target[0] - ox) + 1.25, ...xs.map((x) => Math.abs(x - ox) + 0.5));
    sy = Math.max(1.85, Math.abs(target[1] - oy) + 1.25, ...ys.map((y) => Math.abs(y - oy) + 0.5));
  }
  const k = Math.min((w - 48) / (sx * 2), (h - 55) / (sy * 2));
  const xy = ([x, y]) => [w / 2 + (x - ox) * k, h / 2 + (y - oy) * k];
  if (game) project = (x, y) => [ox + (x - w / 2) / k, oy + (y - h / 2) / k];
  const line = (a, b, col, l = 1, dash = []) => {
    ctx.beginPath();
    ctx.setLineDash(dash);
    ctx.strokeStyle = col;
    ctx.lineWidth = l;
    ctx.moveTo(...a);
    ctx.lineTo(...b);
    ctx.stroke();
    ctx.setLineDash([]);
  };
  function circle(x, y, r, col, l = 0, dash = []) {
    ctx.beginPath();
    ctx.arc(x, y, Math.max(0, r), 0, Math.PI * 2);
    if (l) {
      ctx.setLineDash(dash);
      ctx.strokeStyle = col;
      ctx.lineWidth = l;
      ctx.stroke();
      ctx.setLineDash([]);
    } else {
      ctx.fillStyle = col;
      ctx.fill();
    }
  }
  function halo(x, y, r, col) {
    const g = ctx.createRadialGradient(x, y, 0, x, y, r);
    g.addColorStop(0, col + '42');
    g.addColorStop(1, col + '00');
    circle(x, y, r, g);
  }
  function label(str, x, y, col = '#8398a0', font = '11px Consolas,monospace', align = 'center') {
    ctx.font = font;
    ctx.textAlign = align;
    ctx.fillStyle = col;
    ctx.fillText(str, x, y);
  }
  ctx.fillStyle = '#0d1519';
  ctx.fillRect(0, 0, w, h);
  const grid = k > 48 ? 0.5 : k > 18 ? 1 : 2;
  for (let j = 0; j <= 100 / grid; j++) {
    const n = j * grid,
      [x, y] = xy([n, n]);
    if (x >= 0 && x <= w) line([x, 0], [x, h], j % 4 ? '#182328' : '#223036');
    if (y >= 0 && y <= h) line([0, y], [w, y], j % 4 ? '#182328' : '#223036');
  }
  for (let i = 0; i < 4; i++) {
    const x = i % 2 ? w - 14 : 14,
      y = i > 1 ? h - 14 : 14;
    line([x - 4, y], [x + 4, y], '#61737c');
    line([x, y - 4], [x, y + 4], '#61737c');
  }
  if (target) {
    const [x, y] = xy(target),
      r = k * 1.12;
    halo(x, y, r * 1.45 + 22, '#dc9c29');
    circle(x, y, r, '#f4c9600a');
    circle(x, y, r, '#ffcf68', 1.6);
    circle(x, y, r + 6, '#ffce6845', 1, [2, 5]);
    if (!overview && r > 55) {
      line([x - r, y], [x - 9, y], '#ffc95677', 1, [3, 4]);
      label('1.12', x - r / 2 - 3, y - 8, '#ffdb88');
      for (let i = 0; i < 4; i++) {
        let a = (i * Math.PI) / 2;
        line(
          [x + Math.cos(a) * (r - 4), y + Math.sin(a) * (r - 4)],
          [x + Math.cos(a) * (r + 4), y + Math.sin(a) * (r + 4)],
          '#ffce68',
          1.5,
        );
      }
    }
    halo(x, y, 40, '#fdc342');
    ctx.save();
    ctx.translate(x, y);
    ctx.rotate(Math.PI / 4);
    ctx.fillStyle = '#ffdb7a';
    ctx.fillRect(-6, -6, 12, 12);
    ctx.restore();
  }
  if (game && dest) circle(...xy(dest), 7, 'white', 1, [3, 3]);
  players.forEach((p, i) => {
    const id = f.IDs?.[i] || i + 1,
      color = colors[(id - 1) % 8];
    let [x, y] = xy(p);
    const b = overview ? 9 : 11;
    for (let t = Math.max(1, index - 27); t <= index; t++) {
      const g = arr[t - 1],
        z = arr[t];
      const a0 = g.IDs ? g.IDs.indexOf(id) : i,
        a1 = z.IDs ? z.IDs.indexOf(id) : i;
      if (a0 < 0 || a1 < 0) continue;
      const u = (28 - index + t) / 28;
      ctx.globalAlpha = u * 0.73;
      line(xy(g.Pos[a0]), xy(z.Pos[a1]), color, 1 + u * 3);
      if (t % 3 === 0) circle(...xy(g.Pos[a0]), u * 3.5, color);
    }
    ctx.globalAlpha = 1;
    const stacked = players.slice(0, i).filter((q) => dist(p, q) * k < 25).length;
    if (stacked) circle(x, y, b + 6 + stacked * 4, color, 1.8);
    else {
      halo(x, y, 34, color);
      circle(x, y, b + 6, color + '1c');
      circle(x, y, b, color);
      circle(x, y, b - 4, '#122024');
    }
    const sign = i % 2 ? 1 : -1;
    const off = sign * (25 + 3 * stacked);
    const tag = 'P' + id + (game && id === playSession?.Seat ? ' · 你' : '');
    label(
      tag,
      Math.max(18, Math.min(w - 18, x)),
      Math.min(h - 9, Math.max(19, y + off + 4)),
      color,
      'bold 13px Consolas,monospace',
    );
    if (ghost && dist(ghost.Pos[i], p) > 0.00001) {
      const [a, b] = xy(ghost.Pos[i]);
      line([x, y], [a, b], '#7ad1ff', 2, [3, 2]);
      circle(a, b, 9, '#253d4d');
      circle(a, b, 9, '#8ad6ff', 2, [3, 2]);
      label(
        duel ? data.Duel.DelayMS + ' ms' : '#' + data.Stats.AlternativeACK,
        a - 10,
        b + 29,
        '#96dcff',
        '12px Consolas,monospace',
      );
    }
  });
  if (!game) {
    label(
      'T' + String(f.Tick).padStart(3, '0'),
      25,
      34,
      '#bac9d1',
      'bold 13px Consolas,monospace',
      'left',
    );
    if (target)
      label(
        'P1  ' + score(f) + '  P2',
        w - 24,
        34,
        '#ccd8dd',
        'bold 13px Consolas,monospace',
        'right',
      );
  }
}
function buildRoom(tape) {
  let batch = [],
    out = [];
  const ignored = new Set(data.Stats.RejectedEvents || []);
  for (const [idx, e] of tape.Events.entries()) {
    if (e.Op !== 'step') {
      batch.push({ ...e, ignored: ignored.has(idx) });
      continue;
    }
    const entries = batch;
    batch = [];
    out.push({
      Tick: e.Tick,
      MS: (e.Tick * tape.IntervalNS) / 1e6,
      Pos: e.Players.map((p) => [p.X, p.Y]),
      IDs: e.Players.map((p) => p.Seat),
      Ack: e.Players.map((p) => p.ACK),
      Inputs: entries,
    });
  }
  nativeRows = batch;
  return out;
}
function analyzeEvents() {
  const out = [];
  for (const f of frames) {
    const add = (str, color, tail = '') => out.push({ n: f.Tick, str, color, tail });
    if (!duel) {
      for (const v of f.Inputs)
        if (v.Op !== 'move')
          add('P' + v.Seat + (v.Op === 'join' ? ' 加入' : ' 离开'), colors[(v.Seat - 1) % 8]);
      if (f.Tick === data.Stats.FirstChange)
        add('序号策略首次分歧', '#77cdff', 'P' + data.Stats.ChangedSeat);
      if (f.Inputs.some((v) => v.ignored)) add('丢弃旧输入', '#ffce68');
      if (f.Inputs.some((v) => v.Op === 'move'))
        add('处理移动输入', '#83ddff', f.Inputs.filter((v) => v.Op === 'move').length + ' 条');
      continue;
    }
    f.Mode.forEach((m, i) => {
      if (m === 'stop' || m === 'resume')
        add('P' + (i + 1) + ' ' + mode[m], colors[i], f.Age[i] + ' ms');
    });
    (f.Decisions || []).forEach((v, n) => {
      if (['stale', 'replaced', 'expired', 'timeout-stop'].includes(v))
        add('P' + f.Inputs[n].Seat + ' ' + decision[v], '#a7b6c2', '#' + f.Inputs[n].Seq);
    });
    if (f.Hit) add(hit(f.Hit), f.Hit === 3 ? '#ffce68' : colors[f.Hit - 1], score(f));
    if (f.End) add('终局 · ' + reason[f.End], '#ffce68', score(f));
  }
  return out;
}
function track(root, tick, text, color, tail) {
  const a = elem(root, 'button', '', 'track');
  a.type = 'button';
  elem(a, 'span', 'T' + tick, 'mono');
  elem(a, 'i', '').style.color = color;
  elem(a, 'span', text, 'label');
  elem(a, 'span', tail, 'tail');
  a.onclick = () => {
    pause();
    seek(tick - 1);
    if (innerWidth < 760) $('review').scrollIntoView({ block: 'start' });
  };
  return a;
}
function pause() {
  if (playing) clearInterval(playing);
  playing = null;
  put('play', '▶ 播放');
}
function toggle() {
  if (playing) {
    pause();
    return;
  }
  if (at === frames.length - 1) seek(0);
  put('play', 'Ⅱ 暂停');
  playing = setInterval(() => seek(at + 1), 50 / rate);
}
function details(f, alt) {
  const panel = $('verdict');
  panel.replaceChildren();
  const intro = elem(panel, 'div', '', 'intro');
  const role = elem(intro, 'div', '', 'role');
  elem(role, 'span', '判定详情  /  T' + f.Tick);
  elem(role, 'span', duel ? '20 Hz' : 'TCP', 'lime');
  let title, txt;
  const stopped = f.Mode?.indexOf('stop') ?? -1,
    resumed = f.Mode?.indexOf('resume') ?? -1;
  if (!duel) {
    const s = data.Stats;
    title = f.IDs.length + ' 人在房';
    txt = '局内席位按加入顺序编号。ACK 是本帧实际应用的移动序号。';
    if (f.Tick === s.FirstChange) {
      title = 'P' + s.ChangedSeat + ' · 序号策略首次分歧';
      txt =
        (meta.Guard ? '已启用序号检查。' : '采用最后到达的输入。') +
        (s.RecordedACK === 99 && s.AlternativeACK === 100 ? '旧指令 #99 覆盖了 #100。' : '') +
        '本帧 ACK 为 ' +
        s.RecordedACK +
        '。切换策略后为 ' +
        s.AlternativeACK +
        '。';
    }
  } else if (f.End) {
    title = f.Winner ? 'P' + f.Winner + ' 获胜' : '平局或无胜者';
    txt = reason[f.End] + '，终局比分 ' + score(f) + '。';
  } else if (f.Hit) {
    title = hit(f.Hit);
    txt = '按本帧移动后的坐标计算距离。得分后，下帧切换到新目标。';
  } else if (stopped >= 0) {
    const d = dist(f.Pos[stopped], f.Target);
    title = 'P' + (stopped + 1) + ' 停在' + (d > 1.12 ? '圈外' : '圈内');
    txt =
      '距上次有效输入已过 ' +
      f.Age[stopped] +
      ' ms，服务器在移动前将方向清零。' +
      (d > 1.12 ? '还差 ' + num(d - 1.12) + ' 单位进入得分圈。' : '');
  } else if (f.Decisions?.includes('stale')) {
    title = '旧输入未生效';
    txt = '服务器已接受更大的序号。重复或更旧的输入不延长移动时间，也不刷新重连时限。';
  } else if (resumed >= 0) {
    title = 'P' + (resumed + 1) + ' 恢复输入';
    txt = '沿用原席位和比分，从这一帧开始使用新方向。';
  } else if (f.Tick <= 20) {
    title = '赛前准备';
    txt = '准备阶段仅登记输入序号，不移动、不计分。';
  } else {
    title = '本帧无人得分';
    txt = '双方还没有进入得分圈。只有到目标中心的距离 ≤ 1.12 才加分。';
  }
  elem(intro, 'h3', title);
  elem(intro, 'p', txt);
  const columns = elem(panel, 'div', '', 'scores'),
    box = elem(panel, 'div', '', 'explain');
  const info = (a, b) => {
    const l = elem(box, 'div', '', 'info');
    elem(l, 'span', a);
    elem(l, 'b', b);
  };
  if (duel) {
    f.Pos.forEach((pos, i) => {
      const s = elem(columns, 'div', '', 'stat p' + (i + 1));
      elem(s, 'b', 'P' + (i + 1) + ' 距离');
      const d = dist(pos, f.Target);
      elem(s, 'strong', num(d));
      const bar = elem(s, 'div', '', 'meter');
      elem(bar, 'i', '').style.width = Math.min(100, (62.5 * 1.12) / Math.max(0.001, d)) + '%';
      elem(s, 'div', mode[f.Mode[i]] + ' · #' + f.Ack[i], 'little');
    });
    info('得分半径', '≤ 1.120');
    info('距上次有效输入 P1 / P2', f.Age.join(' / ') + ' ms');
    info('当前目标', '(' + f.Target.join(', ') + ')');
  } else {
    for (let i = 0; i < f.IDs.length; i++)
      info('P' + f.IDs[i] + ' · ACK ' + f.Ack[i], f.Pos[i].map((v) => num(v, 2)).join(', '));
    columns.hidden = true;
  }
  const wrap = elem(panel, 'div', '', 'alternate'),
    altbox = elem(wrap, 'div', '', 'altbox');
  if (!duel) {
    const s = data.Stats;
    elem(altbox, 'h2', meta.Guard ? '序号检查已开启' : '兼容模式 · 后到覆盖');
    if (s.FirstChange) {
      const fmt = (p) => '(' + p.map((v) => num(v, 2)).join(', ') + ')';
      elem(
        altbox,
        'p',
        'T' +
          s.FirstChange +
          ' 实际 ' +
          fmt(s.RecordedPos) +
          '，切换策略后 ' +
          fmt(s.AlternativePos) +
          '。',
      );
      const btn = elem(altbox, 'button', alternate ? '关闭位置对比' : '查看首次分歧 →');
      btn.onclick = () => compare(!alternate);
    }
    if ((local || samples) && s.FirstChange) {
      const btn = elem(
        altbox,
        'button',
        meta.Guard ? '打开兼容模式实测样例' : '打开序号检查实测样例',
      );
      btn.onclick = () => example(!meta.Guard);
    }

    elem(
      altbox,
      'p',
      '已重算 ' +
        frames.length +
        ' 帧，接收 ' +
        (s.Moves + s.Ignored) +
        ' 条移动，忽略 ' +
        s.Ignored +
        ' 条，覆盖 ' +
        s.Replaced +
        ' 条。',
    );
    return;
  }
  const a = data.Duel,
    changed = a.Decision;
  let msg = changed
    ? 'T' +
      changed +
      ' 首次改变判分。实际 ' +
      score(frames[changed - 1]) +
      '，假设 ' +
      score(a.Alternate[changed - 1]) +
      '。'
    : '这局在相同输入下没有出现判分差异。';
  let title2 = '停步时限  500 → ' + a.DelayMS + ' ms';
  if (alternate && alt) {
    title2 = '假设 ' + a.DelayMS + ' ms 才停步';
    msg =
      'P1 距离 ' +
      num(dist(alt.Pos[0], alt.Target)) +
      '，P2 距离 ' +
      num(dist(alt.Pos[1], alt.Target)) +
      '。' +
      hit(alt.Hit) +
      '。' +
      (changed === f.Tick ? '从此帧起判分不同，停止推演。' : '仅改变时限，沿用本局输入。');
  } else if (alternate && !alt)
    msg = 'T' + changed + ' 已出现不同判分。之后玩家的选择可能变化，不推演后续胜负。';
  elem(altbox, 'h2', title2);
  elem(altbox, 'p', msg);
  const cmp = elem(
    altbox,
    'button',
    alternate && alt ? '只看实际判定' : '查看' + (changed ? ' T' + changed : '') + ' 对比 →',
  );
  cmp.onclick = () => compare(!(alternate && alt));
}
function compare(on) {
  pause();
  alternate = on;
  wide = false;
  seek(
    on ? (data.Duel?.Decision || data.Duel?.Changed || data.Stats?.FirstChange || at + 1) - 1 : at,
  );
}
function drawInputs() {
  let items = [];
  for (let t = at; t >= 0 && items.length < 16; t--) {
    const f = frames[t],
      ins = f.Inputs || [];
    for (let n = ins.length - 1; n >= 0 && items.length < 16; n--) {
      const v = ins[n],
        id = v.Seat;
      let what =
        'P' + id + '  #' + (v.Seq || 0) + '   (' + num(v.X || 0, 2) + ', ' + num(v.Y || 0, 2) + ')';
      let tag;
      if (duel) tag = decision[f.Decisions[n]];
      else if (v.Op !== 'move') {
        what = 'P' + id;
        tag = v.Op === 'leave' ? '离开' : '加入';
      } else
        tag = v.ignored
          ? '旧序号 · 忽略'
          : ins.slice(n + 1).some((q) => q.Seat === id && q.Op === 'move' && !q.ignored)
            ? '同帧覆盖'
            : f.IDs.includes(id)
              ? '采用'
              : '已离场';
      items.push([f.Tick, what, colors[(id - 1) % 8], tag]);
    }
  }
  const n = $('inputs');
  n.replaceChildren();
  for (const [tick, label, col, tail] of items) track(n, tick, label, col, tail);
  if (!items.length) elem(n, 'p', '此前暂无输入');
  n.scrollTop = 0;
}
function seek(i) {
  if (!frames.length) return;
  at = Math.max(0, Math.min(frames.length - 1, i));
  const f = frames[at];
  let alt = alternate ? data.Duel?.Alternate[at] : null;
  if (!duel && alternate && f.Tick === data.Stats.FirstChange)
    alt = {
      Pos: f.Pos.map((p, j) => (f.IDs[j] === data.Stats.ChangedSeat ? data.Stats.AlternativePos : p)),
    };
  put('stamp', num(f.MS / 1000, 2) + ' s');
  put('counter', f.Tick + ' / ' + frames.length);
  put('zoom', wide ? '局部' : '全场');
  put('compare', alternate ? '退出对比' : duel ? '比较停步时限' : '比较序号策略');
  $('compare').classList.toggle('on', alternate);
  $('range').value = at + 1;
  put(
    'caption',
    alt ? '蓝色虚线 · 假设位置' : duel ? '黄色圆圈 · 服务端判定范围' : '局内席位 · 按加入顺序编号',
  );
  arena($('map'), frames, at, wide, alt);
  details(f, alt);
  for (const ev of events) ev.el?.classList.toggle('chosen', ev.n === f.Tick);
  if (!playing || at % 3 === 0 || at === frames.length - 1) drawInputs();
  if (at === frames.length - 1) pause();
}
function loadReview(p) {
  if (p.Room && !p.Stats.Ticks) throw Error('记录仅有入退房，无移动快照。可用命令行 verify 核对。');
  if (!onScreen('review')) return;
  data = p;
  duel = !!p.Duel;
  wide = false;
  alternate = false;
  const a = p.Duel,
    r = a?.Record;
  meta = r || p.Room;
  frames = duel ? r.Frames : buildRoom(p.Room);
  const demo = r?.Source === 'scenario',
    last = frames.at(-1);
  const focus =
    p.Stats?.FirstChange ||
    a?.Decision ||
    frames.find((f) => f.Mode?.includes('stop'))?.Tick ||
    frames.find((f) => f.Hit)?.Tick ||
    frames.find((f) => f.Inputs?.some((v) => v.Op === 'move'))?.Tick ||
    1;
  put(
    'meta',
    duel
      ? (demo ? '受控样例' : r.Source === 'duo' ? '真人双席' : '人机对战') +
          '   /   ' +
          r.ID +
          '   /   ' +
          frames.length +
          ' 帧'
      : 'TCP   /   原生房间   /   ' + p.Stats.Joins + ' 次加入',
  );
  put(
    'headline',
    demo
      ? 'P1 为什么没得分？'
      : duel
        ? '对局复盘 · ' + score(last)
        : p.Stats.FirstChange
          ? '旧输入会让玩家折返吗？'
          : '移动输入复核',
  );
  put('matchtag', duel ? 'PICKUP  /  01' : 'ROOM  /  TCP');
  put(
    'foot',
    duel
      ? '规则 pickup.1　·　终局 ' +
          score(last) +
          '　·　停步 ' +
          a.Stops +
          ' 次　·　恢复 ' +
          a.Resumes +
          ' 次　·　旧输入 ' +
          a.Stale +
          ' 条　·　同帧覆盖 ' +
          a.Replaced +
          ' 条。' +
          (demo ? '样例由 Go 固定时钟生成，非真实网络测量。' : '') +
          '重算只能验证所给输入与结果的一致性，不能证明文件来源。'
      : '仅复核房间成员、移动与 ACK。' +
          nativeRows.length +
          ' 条末尾事件发生在最后一帧之后。记录不含账号、客户端画面或公网时延。',
  );
  show('compare', duel || !!p.Stats?.FirstChange);
  $('range').max = frames.length;
  const list = $('rail'),
    marks = $('markers');
  list.replaceChildren();
  marks.replaceChildren();
  events = analyzeEvents();
  put('eventCount', events.length + ' 条');
  for (const ev of events.slice(0, 350)) {
    ev.el = track(list, ev.n, ev.str, ev.color, ev.tail);
    const m = elem(marks, 'i', '');
    m.style.left = ((ev.n - 1) / Math.max(frames.length - 1, 1)) * 100 + '%';
    m.style.background = ev.color;
  }
  if (events.length > 350) elem(list, 'p', '仅列前 350 条，仍可逐帧查看所有输入。');
  list.scrollTop = 0;
  seek(focus - 1);
}
$('play').onclick = toggle;
$('speed').onclick = () => {
  const p = !!playing;
  pause();
  rate = rate === 1 ? 0.25 : rate === 0.25 ? 0.5 : 1;
  put('speed', rate + '×');
  if (p) toggle();
};
$('back').onclick = () => {
  pause();
  seek(at - 1);
};
$('forward').onclick = () => {
  pause();
  seek(at + 1);
};
$('next').onclick = () => {
  pause();
  seek((events.find((v) => v.n > at + 1) || events[0] || { n: 1 }).n - 1);
};
$('zoom').onclick = () => {
  wide = !wide;
  seek(at);
};
$('range').oninput = (e) => {
  pause();
  seek(+e.target.value - 1);
};
$('compare').onclick = () => compare(!alternate);
$('json').onclick = () =>
  download(
    new Blob([JSON.stringify(meta)], { type: 'application/json' }),
    (meta.ID || 'room') + '.json',
  );
$('open').onclick = () => $('file').click();
$('file').onchange = async (e) => {
  const file = e.target.files[0];
  if (!file) return;
  try {
    if (file.size > 5 * 1024 * 1024) throw Error('文件上限 5 MiB');
    loadReview(await request('/analyze', await file.text()));
  } catch (err) {
    warn('复核失败 · ' + err.message);
  } finally {
    e.target.value = '';
  }
};
$('share').onclick = async () => {
  try {
    download(await request('/download', meta), (meta.ID || 'room') + '.html');
  } catch (e) {
    warn(e.message);
  }
};
$('reset').onclick = () => loadReview(initial);
async function example(guard) {
  if (samples) {
    loadReview(samples[guard ? 1 : 0]);
    return;
  }
  try {
    loadReview(await request('/example?guard=' + (guard ? 1 : 0)));
  } catch (e) {
    warn(e.message);
  }
}
$('tcp').onclick = () => example(false);
$('inspect').onclick = () => {
  if (onScreen('review')) seek(at);
};
async function library() {
  if (!onScreen('library')) return;
  const list = $('items');
  list.replaceChildren();
  try {
    const arr = await request('/cases');
    if (!arr.length) elem(list, 'div', '还没有战报。结束一局后会自动保存在本机。', 'rec');
    for (const v of arr) {
      const row = elem(list, 'button', '', 'rec');
      elem(row, 'b', v.ID, 'mono');
      elem(row, 'span', new Date(v.When).toLocaleString(), 'little');
      elem(row, 'span', Math.ceil(v.Size / 1024) + ' KB ↗', 'little');
      row.onclick = async () => {
        try {
          loadReview(await request('/cases?id=' + v.ID));
        } catch (e) {
          warn(e.message);
        }
      };
    }
  } catch (e) {
    warn(e.message);
  }
}
$('history').onclick = $('reload').onclick = library;
const cache = 'orbit-v2-seat';
function remember() {
  try {
    if (playSession) sessionStorage.setItem(cache, JSON.stringify(playSession));
    else sessionStorage.removeItem(cache);
  } catch {}
}
function lobby() {
  if (!onScreen('match')) return;
  if (playSession) {
    drawLive();
    return;
  }
  dest = null;
  keys.clear();
  exiting = false;
  freeze = 0;
  seq = 0;
  put('gameTitle', '抢占光点');
  put('help', '开一局后，服务器会保留输入和判分，结束时自动复盘。');
  put('liveState', '准备就绪');
  put('liveScore', 'P1　0 ∶ 0　P2');
  show('actions', false);
  show('setup', true);
  live = {
    Pos: [
      [60, 50],
      [57.071, 57.071],
    ],
    Target: [54, 51.7],
    Score: [0, 0],
  };
  drawLive();
}
function drawLive() {
  if (!live) return;
  arena($('game'), [{ ...live, Target: live.Next || live.Target }], 0, true, null, true);
}
const cmd = (Action, opt = {}) =>
  request('/api', { Action, Code: playSession?.Code || '', ...opt }, playSession?.Key || '');
async function start(action, id) {
  if (busy || playSession) return;
  busy = true;
  warn();
  try {
    const d = await cmd(action, id ? { Code: id } : {});
    playSession = { Key: d.Key, Seat: d.Seat, Code: d.Code };
    remember();
    seq = d.Seq;
    history.replaceState(null, '', location.pathname);
    show('join', false);
    mount();
  } catch (e) {
    warn(e.message);
  } finally {
    busy = false;
  }
}
function mount() {
  onScreen('match');
  show('setup', false);
  show('actions', true);
  put('gameTitle', '房间 ' + playSession.Code + '  ·  P' + playSession.Seat);
  $('invite').href = '/#join=' + playSession.Code;
  show('invite', false);
  show('gap', false);
  setTimeout(poll, 1);
}
function vector() {
  let x =
    Number(keys.has('ArrowRight') || keys.has('KeyD')) -
    Number(keys.has('ArrowLeft') || keys.has('KeyA'));
  let y =
    Number(keys.has('ArrowDown') || keys.has('KeyS')) -
    Number(keys.has('ArrowUp') || keys.has('KeyW'));
  if (dest && live) {
    const p = live.Pos[playSession.Seat - 1];
    x = dest[0] - p[0];
    y = dest[1] - p[1];
    if (Math.hypot(x, y) < 0.23) {
      dest = null;
      return [0, 0];
    }
  }
  const d = Math.hypot(x, y) || 1;
  return [x / d, y / d];
}
function endSession() {
  playSession = null;
  exiting = false;
  freeze = 0;
  dest = null;
  seq = 0;
  keys.clear();
  remember();
}
async function poll() {
  if (!playSession || busy) return;
  if (!exiting && freeze > performance.now()) {
    put('liveState', '停发 ' + num((freeze - performance.now()) / 1000, 1) + ' s');
    setTimeout(poll, 70);
    return;
  }
  busy = true;
  const before = performance.now();
  try {
    const [X, Y] = vector();
    const s = await cmd(exiting ? 'leave' : seq === 0 ? 'status' : 'sync', { Seq: ++seq, X, Y });
    seq = Math.max(seq, s.Seq);
    live = s.Current;
    const wait = s.Phase === 'waiting';
    show('invite', wait);
    show('gap', !wait);
    if (s.Phase === 'finished') {
      const r = await cmd('record');
      const p = await request('/analyze', r);
      let state = s.Save;
      for (let i = 0; i < 10 && state === 'saving'; i++) {
        await new Promise((res) => setTimeout(res, 80));
        state = (await cmd('status')).Save;
      }
      endSession();
      loadReview(p);
      if (state !== 'saved') warn('未确认归档成功，请导出 JSON 保存。本机战报最多保留 64 份。');
    } else if (wait || s.Phase === 'playing') {
      warn();
      drawLive();
      put('liveScore', 'P1　' + score(live) + '　P2');
      put(
        'liveState',
        wait
          ? '等待对手'
          : live.Tick <= 20
            ? '准备 ' + num((20 - live.Tick) / 20, 1)
            : num((620 - live.Tick) / 20, 1) + ' s · T' + live.Tick,
      );
      put(
        'help',
        wait
          ? '在同一台电脑的新标签页加入。两分钟后关闭等待。'
          : '你是 P' +
              s.Seat +
              '　·　已用输入 #' +
              live.Ack.join(' / #') +
              '　·　点选位置或按 WASD　·　暂停只影响本页请求',
      );
    } else {
      endSession();
      lobby();
      warn('该房间已结束或等待超时。');
    }
  } catch (e) {
    if (/不存在|不匹配|凭证|被回收/.test(e.message)) {
      endSession();
      lobby();
    }
    warn(e.message);
  } finally {
    busy = false;
    if (playSession) setTimeout(poll, Math.max(5, 50 - (performance.now() - before)));
  }
}
$('bot').onclick = () => start('bot');
$('create').onclick = () => start('create');
$('lobby').onclick = lobby;
$('leave').onclick = () => {
  exiting = true;
  freeze = 0;
};
$('gap').onclick = () => {
  freeze = performance.now() + 3000;
};
$('game').onpointerdown = (e) => {
  if (!playSession || !project) return;
  const b = $('game').getBoundingClientRect();
  dest = project(e.clientX - b.left, e.clientY - b.top);
};
addEventListener('keydown', (e) => {
  if (playSession && /^(Arrow(Up|Down|Left|Right)|Key[WASD])$/.test(e.code)) {
    e.preventDefault();
    keys.add(e.code);
    dest = null;
  }
  if (screen === 'review' && e.target.tagName !== 'INPUT') {
    if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
      e.preventDefault();
      pause();
      seek(at + (e.key === 'ArrowLeft' ? -1 : 1));
    }
    if (e.code === 'Space' && e.target.tagName !== 'BUTTON') {
      e.preventDefault();
      toggle();
    }
  }
});
addEventListener('keyup', (e) => keys.delete(e.code));
addEventListener('blur', () => {
  keys.clear();
  dest = null;
});
addEventListener('resize', () => {
  if (screen === 'review') seek(at);
  if (screen === 'match') drawLive();
});
document.body.classList.toggle('online', local);
put('identity', local ? '本机服务 · 20 Hz' : '离线报告 · 生成时已复核');
for (const id of ['lobby', 'history', 'open', 'share']) show(id, local);
for (const id of ['reset', 'tcp']) show(id, local || !!samples);
loadReview(initial);
if (local) {
  const id = new URLSearchParams(location.hash.slice(1)).get('join');
  if (id && /^[A-Z2-7]{10}$/.test(id)) {
    lobby();
    show('join', true);
    put('join', '加入 ' + id);
    $('join').onclick = () => start('join', id);
  } else {
    try {
      playSession = JSON.parse(sessionStorage.getItem(cache));
    } catch {}
    if (playSession) mount();
  }
}
