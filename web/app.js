'use strict';
const $ = s => document.querySelector(s);
const esc = s => String(s ?? '').replace(/[&<>"']/g, c => ({
  '&': '&amp;',
  '<': '&lt;',
  '>': '&gt;',
  '"': '&quot;',
  "'": '&#39;'
} [c]));
const paths = {
  cluster: 'M9 3h6v6H9zM3 15h6v6H3zM15 15h6v6h-6zM12 9v3m-6 3v-3h12v3',
  data: 'M4 6a8 3 0 1 0 16 0 8 3 0 1 0-16 0v12c0 4 16 4 16 0V6M4 12c0 4 16 4 16 0',
  lab: 'M9 3h6M10 3v7l-6 9q-1 2 2 2h12q3 0 2-2l-6-9V3M7 15h10',
  logs: 'M2 12h5l3-8 4 16 3-8h5',
  perf: 'M4 18a9 9 0 1 1 16 0H4ZM12 14l5-5M11 14a1 1 0 1 0 2 0 1 1 0 1 0-2 0',
  arrow: 'M9 6l6 6-6 6',
  next: 'M4 12h16m-6-6 6 6-6 6',
  clock: 'M3 11a9 9 0 1 1 2 7M3 5v6h5m4-4v6l4 2',
  crown: 'M3 6l5 5 4-7 4 7 5-5-3 11H6zM7 20h10',
  check: 'M5 12l5 5L20 7',
  shield: 'M12 2l8 3v7q-1 6-8 10-7-4-8-10V5zM8 12l3 3 5-6',
  reload: 'M20 6v5h-5M4 18v-5h5M20 11a8 8 0 0 0-15-3m-1 5a8 8 0 0 0 15 3',
  plus: 'M4 12h16M12 4v16',
  play: 'M6 3l14 9-14 9z',
  download: 'M12 3v12m-5-5 5 5 5-5M4 16v5h16v-5',
  search: 'M16 16l5 5M3 10a7 7 0 1 0 14 0 7 7 0 1 0-14 0',
  stop: 'M5 5h14v14H5z',
  box: 'M3 7l9-5 9 5v10l-9 5-9-5zM3 7l9 5 9-5M12 12v10'
};
const icon = k => '<svg class="icon ' + k + '" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="' + paths[k] + '"/></svg>';
const pages = {
  cluster: ['Cluster overview', 'Cluster overview'],
  data: ['Data explorer', 'Data explorer'],
  lab: ['Resilience lab', 'Resilience lab'],
  logs: ['Replication', 'Replication observatory'],
  perf: ['Performance', 'Performance & verification']
};
const labels = {
  healthy: 'Healthy workload',
  failover: 'Leader failover',
  quorum: 'Quorum loss',
  snapshot: 'Snapshot recovery',
  verify: 'Consistency check',
  traffic: 'Live traffic'
};
const pill = (s, kind = '', i = '') => '<span class="pill ' + kind + '">' + (i ? icon(i) : '<i class="dot"></i>') + s + '</span>';
const btn = (text, action, cls = '', i = '', disabled = false) => '<button data-do="' + action + '" class="' + cls + '" ' + (disabled ? 'disabled' : '') + '>' + (i ? icon(i) : '') + text + '</button>';
const head = (text, extra = '', i = '') => '<div class="head"><h2>' + (i ? icon(i) : '') + text + '</h2>' + extra + '</div>';
const panel = body => '<div class="panel">' + body + '</div>';
const line = (title, desc, action, extra = '') => '<div class="line">' + extra + '<div class="info"><h3>' + title + '</h3><p>' + desc + '</p></div>' + action + '</div>';
const stat = (name, value, unit = '', extra = '') => '<div class="stat"><p>' + name + '</p><div class="num between"><span>' + value + ' <small>' + unit + '</small></span>' + extra + '</div></div>';
const table = (header, rows) => '<div class="scroll"><table><thead><tr>' + header.map(h => '<th>' + h + '</th>').join('') + '</tr></thead><tbody>' + rows.map(row => '<tr>' + row.map((s, i) => '<td class="' + (header[i] === 'Value' ? 'value' : '') + '">' + s + '</td>').join('') + '</tr>').join('') + '</tbody></table></div>';
const time = d => new Date(d).toISOString().slice(11, 19);
const num = n => Number(n).toLocaleString('en-US', {
  maximumFractionDigits: 2
});
const duration = s => Math.floor(s / 60) + 'm ' + Math.floor(s % 60) + 's';
const fields = obj => '<dl>' + Object.entries(obj).map(([k, v]) => '<dt>' + esc(k) + '</dt><dd>' + esc(v) + '</dd>').join('') + '</dl>';
const dot = '<i class="dot"></i>';
let v, page, leader, lastLeader, toastTimer, loading = false,
  offline = false;

function toast(text) {
  clearTimeout(toastTimer);
  $('#toast').textContent = text;
  $('#toast').hidden = false;
  toastTimer = setTimeout(() => $('#toast').hidden = true, 2800)
}

function rack(mode) {
  const [top, left, right, led] = mode === 'chief' ? ['#68e3c9', '#087d70', '#10ad92', '#bffff0'] : mode === 'down' ? ['#d1d6df', '#8a94a4', '#a5aebd', '#ff9c91'] : ['#bbcddd', '#3c526b', '#6c89a3', '#67ffcd'];
  return '<svg class="rack" viewBox="0 0 76 78" aria-hidden="true"><path fill="#162941" opacity=".09" d="M2 59L38 43l36 16-36 18z"/>' + [32, 17, 2].map(y => '<g transform="translate(0 ' + y + ')"><path fill="' + left + '" d="M5 15l33 14v12L5 27Z"/><path fill="' + right + '" d="M71 15 38 29v12l33-14Z"/><path fill="' + top + '" d="M5 15 38 1 71 15 38 29Z"/><path stroke="#fff" opacity=".65" fill="none" d="M5 15 38 29 71 15"/><path stroke="#102e43" stroke-width="2.4" opacity=".6" d="M12 24l15 6"/><path stroke="' + led + '" stroke-width="3" d="M58 27l3-1m3-1 3-1"/></g>').join('') + '</svg>';
}

function role(n) {
  if (!n.Online) return pill('Offline', 'off');
  if (n.Isolated) return pill('Isolated', 'wait');
  if (n.ID === v.Leader) return pill('Leader', '', 'crown');
  if (n.Role === 'Candidate' || n.Role === 'Leader') return pill(n.Role === 'Leader' ? 'Unconfirmed' : 'Candidate', 'wait');
  return pill(n.Role || 'Starting', 'dim');
}

function lag(n) {
  return leader && n.Online && !n.Isolated ? Math.max(0, leader.Commit - n.Applied) : null
}

function mode(n) {
  return !n.Online || n.Isolated ? 'down' : n.ID === v.Leader ? 'chief' : ''
}

function node(n, position) {
  return '<button class="node ' + mode(n) + ' ' + position + '" data-do="node:' + n.ID + '"><div class="row">' + rack(mode(n)) + '<div><b>Node ' + n.ID + (n.Online && !n.Isolated ? dot : '') + '</b>' + role(n) + '</div>' + icon('arrow') + '</div><div class="between"><span>Applied <strong>' + (n.Online ? num(n.Applied) : '—') + '</strong></span><span>Lag <strong>' + (lag(n) ?? '—') + '</strong></span></div></button>';
}

function wire(n, right) {
  const l = lag(n),
    status = !n.Online ? 'Offline' : n.Isolated ? 'Isolated' : l === null ? 'Waiting' : l ? 'Catching up' : 'In sync';
  return '<div class="wire ' + (right ? 'right ' : '') + (l === null ? 'broken' : l ? 'catching' : '') + '"></div><span class="pill sync ' + (!n.Online ? 'off' : l === 0 ? '' : 'wait') + '" style="left:' + (right ? 75 : 25) + '%">' + (l === 0 ? icon('check') : '') + status + '</span>';
}

function events(count = 80) {
  const es = (v.Events || []).slice(0, count);
  return '<div class="events">' + es.map(e => '<div class="event"><time>' + time(e.At) + '</time>' + pill(e.Source, ['Raft', 'Storage', 'Process'].includes(e.Source) ? 'dim' : e.Source === 'Control' ? 'wait' : '') + '<strong>' + (e.Node ? 'Node ' + e.Node : 'Cluster') + '</strong><span>' + esc(e.Message) + '</span></div>').join('') + '</div>';
}

function graph() {
  const a = v.Rates || [],
    peak = Math.max(1, ...a);
  if (a.length < 2) return '';
  return '<svg viewBox="0 0 80 26" aria-label="Successful requests per second"><polyline fill="none" stroke="#0aad8c" stroke-width="2" stroke-linejoin="round" points="' + a.map((x, i) => i * 80 / (a.length - 1) + ',' + (24 - x * 22 / peak)).join(' ') + '"/></svg>';
}
const health = () => leader ? pill('Quorum healthy', '', 'shield') : v.Quorum ? pill('Electing leader', 'wait') : pill('Quorum lost', 'off');

function cluster() {
  const top = leader || v.Nodes.find(n => n.ID === lastLeader) || v.Nodes[0],
    [a, b] = v.Nodes.filter(n => n !== top);
  const term = Math.max(...v.Nodes.map(n => n.Term));
  return panel(head('Cluster topology', '<div class="right"><span>Voters <b>' + v.Available + ' / 3</b></span><span>Term <b>' + (term || '—') + '</b></span>' + health() + '</div>', 'cluster') +
      '<div class="map">' + wire(a, false) + wire(b, true) + node(top, 'first') + node(a, '') + node(b, 'last') + '</div><div class="stats">' +
      stat('Throughput', num(v.Rate), 'ops/s', graph()) + stat('Leader latency', leader?.Requests ? num(leader.Latency) : '—', 'ms') + stat('Write acknowledgements', num(v.Writes)) + stat('Rejected / ambiguous', num(v.Rejected) + ' / ' + num(v.Ambiguous)) + '</div>') +
    panel(head('Recent activity', btn('View all events', 'go:logs', 'link', 'next'), 'clock') + events(5));
}

function lab() {
  const why = leader ? 'Node ' + v.Leader + ' is leading. Writes require two of three voters.' : v.Quorum ? 'Voters are available. Waiting for a confirmed leader.' : 'Only ' + v.Available + ' of 3 voters available. Writes and authoritative reads need a majority.';
  return '<div class="notice ' + (leader ? 'good' : v.Quorum ? '' : 'bad') + '"><b>' + why + '</b></div><div class="grid">' +
    panel(head('Managed voters', health(), 'cluster') + v.Nodes.map(n => line('Node ' + n.ID + role(n), n.Online ? 'Term ' + n.Term + ' · Applied ' + num(n.Applied) : 'Stopped process', mode(n) === 'down' ? btn(n.Isolated ? 'Reconnect' : 'Restore', 'restore:' + n.ID, 'primary', 'reload') : btn('Isolate', 'isolate:' + n.ID) + btn('Stop', 'stop:' + n.ID, 'danger', 'stop'), rack(mode(n)))).join('') +
      '<div class="pad"><p>Stop crashes the managed process. Isolate closes its Raft connections while keeping HTTP diagnostics available.</p></div>') +
    panel(head('Scenarios', '', 'lab') + line('Live traffic', '120 writes, paced at 100 ms', btn('Start', 'run:traffic', '', 'play', !!v.Running)) + line('Leader failure', 'Stop the elected voter', btn('Crash leader', 'stop:' + v.Leader, 'danger', '', !leader)) + line('Quorum loss', 'Stop both followers', btn('Lose quorum', 'minority:all', 'danger', '', !leader || v.Available < 3)) + line('Data integrity', 'Compare all three states', btn('Verify', 'run:verify', '', 'check', !!v.Running))) +
    '</div>' + panel(head('Lab activity', v.Runs?.length ? '<small>' + esc(v.Runs[0].Note) + '</small>' : '', 'clock') + events(8));
}

function logs() {
  const commit = leader?.Commit;
  return panel(head('Replication progress', health(), 'logs') + table(['Node', 'Role', 'Leader', 'Term', 'Log', 'Commit', 'Applied', 'Snapshot', 'Lag'], v.Nodes.map(n => [btn('Node ' + n.ID, 'node:' + n.ID, 'link'), role(n), ...(n.Online ? [n.Leader || '—', n.Term, n.Log, n.Commit, n.Applied, n.Snapshot] : Array(6).fill('—')), (lag(n) ?? '—') + '<div class="progress"><div style="width:' + (lag(n) === null ? 0 : Math.min(100, 100 * n.Applied / (commit || 1))) + '%"></div></div>'])) +
      '<div class="pad"><p>Local observations may be stale. Lag compares each applied index with the observed leader commit index.</p></div>') +
    panel(head('Process telemetry', '<small>' + v.Changes + ' confirmed leaderships · ' + v.Recoveries + ' recoveries</small>', 'box') +
      table(['Node', 'Uptime', 'Requests', 'Errors', 'Mean latency', 'Revision', 'Restores', 'Storage'], v.Nodes.map(n => ['Node ' + n.ID, ...(n.Online ? [duration(n.Uptime), n.Requests, n.Errors, num(n.Latency) + ' ms', n.Revision, n.Restores, btn('Snapshot', 'snapshot:' + n.ID, 'link')] : Array(7).fill('—'))]))) +
    panel(head('Operational timeline', '<small>UTC · Last 80 observations</small>', 'clock') + events());
}

function report(r, i) {
  const statMS = (s, n) => stat(s, num(n), 'ms');
  let stats = '',
    note = r.Note;
  switch (r.Kind) {
    case 'healthy':
      stats = stat('Writes / sec', num(r.Writes.PerSecond)) + stat('Reads / sec', num(r.Reads.PerSecond)) + statMS('Write p95', r.Writes.P95MS) + statMS('Read p95', r.Reads.P95MS);
      note = r.Writes.OK + ' writes · ' + r.Reads.OK + ' reads · ' + r.Missing + ' missing';
      break;
    case 'failover':
      stats = statMS('Election', r.ElectionMS) + statMS('Write resumed', r.ResumeMS) + stat('Missing', r.Missing) + stat('Retry errors', r.RetryErrors);
      note = 'Node ' + r.Before + ' → ' + r.After + ' · ' + r.Writes.OK + ' acknowledged · ' + r.Writes.Rejected + ' rejected · ' + r.Writes.Ambiguous + ' ambiguous';
      break;
    case 'quorum':
      note = 'Minority response · ' + r.MinorityResult + ' · Write resumed in ' + num(r.ResumeMS) + ' ms';
      break;
    case 'snapshot':
      note = 'Index ' + r.SnapshotIndex + ' · Created in ' + num(r.SnapshotMS) + ' ms · Restored in ' + num(r.RestoreMS) + ' ms · Caught up in ' + num(r.CatchUpMS) + ' ms';
      break;
  }
  return '<div class="summary"><div class="between"><h3>' + labels[r.Kind] + pill(!r.Passed ? 'Failed' : r.Kind === 'traffic' ? 'Finished' : 'Passed', r.Passed ? '' : 'off') + '</h3>' + btn(time(r.At), 'report:' + i, 'link', 'arrow') + '</div><p>' + esc(note) + '</p>' + (stats ? '<div class="stats">' + stats + '</div>' : '') + '</div>';
}

function perf() {
  const copy = ['500 writes and 500 reads · 5 clients', 'Crash leader during 100 writes', 'Probe a single remaining voter', 'Restart a voter from disk', 'Compare records and receipts'];
  return '<div class="grid">' + panel(head('Experiment history', '<small>UTC · Latest 20</small>', 'clock') + ((v.Runs || []).map(report).join('') || '<p class="empty">Run an experiment to view measurements here.</p>')) +
    panel(head('Run verification', '', 'perf') + Object.keys(labels).slice(0, 5).map((k, i) => line(labels[k], copy[i], btn('Run', 'run:' + k, '', 'play', !!v.Running))).join('') +
      '<div class="pad"><p>Experiments write persistent test keys. Failure tests temporarily stop and restore real voters. Reports last until the supervisor exits.</p></div>') + '</div>';
}
const messages = {
  invalid: 'Use a valid key, operation ID, value and revision.',
  missing: 'Key does not exist.',
  unknown_id: 'No outcome recorded yet. An earlier request may still commit.',
  id_conflict: 'Operation ID already used for a different request.',
  revision_conflict: 'Revision changed. Fetch the key and review the latest value.',
  dataset_full: 'Record limit reached.',
  history_full: 'Operation history is full. New mutations are disabled.',
  unavailable: 'No confirmed leader. Restore a majority and retry.',
  not_leader: 'Leadership changed. Retry with the same ID.',
  ambiguous: 'Commit unknown. Retry the same request with the same ID.',
  restore_first: 'Restore all voters and wait for a leader.',
  busy: 'Another operation is in progress.',
  control_unavailable: 'Node control unavailable.'
};
async function api(path, method = 'GET', payload, id) {
  const headers = {
    'Content-Type': 'application/json'
  };
  if (id) headers['Idempotency-Key'] = id;
  const response = await fetch('/api/' + path, {
    method,
    headers,
    body: payload ? JSON.stringify(payload) : undefined,
    signal: AbortSignal.timeout(9000)
  });
  return response.json();
}
let records = [],
  pending = null,
  operating = false,
  after = '',
  next = '',
  browseID = 0;

function data() {
  return '<div class="grid data">' + panel(head('Committed records', pill('Authoritative', '', 'shield'), 'data') +
      '<div id="rows"></div><div class="between pad"><small id="count"></small><div class="row">' + btn('First', 'first') + btn('Next', 'next', '', 'next') + '</div></div>') +
    panel(head('Record editor', btn('Clear', 'clear', 'link'), 'box') + '<div class="pad"><div class="field"><label for="key">Key</label><div class="row"><input id="key" maxlength="96" placeholder="e.g. orders.1042">' + btn('Get', 'get', '', 'search') + '</div></div><div class="field"><label for="value">Value</label><textarea id="value" placeholder="Up to 2,048 UTF-8 bytes"></textarea></div><div class="field"><label for="revision">Expected revision for conditional update</label><input type="number" min="1" id="revision" placeholder="Retrieve a key to load its revision"></div><div class="actions">' + btn('Save', 'put', 'primary', 'check') + btn('Compare & swap', 'cas') + btn('Delete', 'delete', 'danger') + '</div><div id="result" role="status"></div></div>') +
    '</div>' + panel(head('Operation lookup', '', 'clock') + '<div class="pad"><div class="row"><input id="opid" aria-label="Operation ID" placeholder="Mutation ID">' + btn('Look up', 'outcome', '', 'search') + '</div><div id="receipt"></div></div>');
}

function editor(row) {
  $('#key').value = row?.key || '';
  $('#value').value = row?.value || '';
  $('#revision').value = row?.revision || '';
  $('#result').innerHTML = '';
}
async function browse() {
  const id = ++browseID;
  const out = await api('kv?after=' + encodeURIComponent(after)).catch(() => ({
    code: 'unavailable'
  }));
  if (page !== 'data' || id !== browseID) return;
  records = out.records || [];
  next = out.next || '';
  $('#rows').innerHTML = records.length ? table(['Key', 'Value', 'Revision'], records.map((r, i) => [btn(esc(r.key), 'edit:' + i, 'link'), esc(r.value), '<code>' + r.revision + '</code>'])) : '<p class="empty">' + (messages[out.code] || 'No records yet. Save your first key in the editor.') + '</p>';
  $('#count').textContent = records.length + ' shown · ' + v.Limit + ' record limit';
  $('[data-do="first"]').disabled = !after;
  $('[data-do="next"]').disabled = !next;
}

function showResult(out) {
  const good = out.code === 'ok';
  $('#result').innerHTML = '<div class="notice ' + (good ? 'good' : 'bad') + '">' + (good ? 'Committed · revision ' + (out.revision || out.record?.revision) : esc(messages[out.code] || out.code)) + (pending ? '<br>' + btn('Retry same ID', 'retry', 'link') : '') + '</div>';
  if (out.id) $('#opid').value = out.id;
}
async function operation(action) {
  const key = $('#key').value;
  const path = 'kv/' + encodeURIComponent(key);
  if (action === 'outcome') {
    if (!$('#opid').value) return toast('Enter a mutation ID.');
    const out = await api('operations/' + encodeURIComponent($('#opid').value));
    $('#receipt').innerHTML = fields({
      Outcome: out.code,
      Revision: out.revision ?? '—'
    });
    return;
  }
  if (action !== 'retry' && (!/^[a-zA-Z0-9_.:-]{1,96}$/.test(key) || key === '.' || key === '..')) return toast('Enter a valid key using letters, digits, dots, colons, underscores or hyphens.');
  if (action === 'get') {

    const out = await api(path);
    if (out.record) editor(out.record);
    showResult(out);
    return;
  }
  if (action !== 'retry') {
    if (pending && !confirm('A previous request is unresolved. Start a new operation with a new ID?')) return;
    if (!key || action === 'cas' && !Number($('#revision').value)) return toast('Enter the key and any required revision.');
    if (action === 'delete' && !confirm('Delete ' + key + '?')) return;
    const payload = action === 'delete' ? undefined : {
      value: $('#value').value
    };
    if (action === 'cas') payload.expected = Number($('#revision').value);
    pending = {
      path,
      method: {
        put: 'PUT',
        delete: 'DELETE',
        cas: 'PATCH'
      } [action],
      payload,
      id: crypto.randomUUID()
    };
  }
  const req = pending;
  if (!req) return;
  const out = await api(req.path, req.method, req.payload, req.id).catch(() => ({
    code: 'ambiguous',
    id: req.id
  }));
  if (!['ambiguous', 'unavailable', 'not_leader', 'busy'].includes(out.code)) pending = null;
  if (page !== 'data') return;
  if (out.code === 'ok') {
    $('#revision').value = req.method === 'DELETE' ? '' : out.revision;
    after = '';
    await browse();
  }
  if (page === 'data') showResult(out);
}

function detail(text) {
  $('#detail').innerHTML = text;
  $('dialog').showModal();
}

function render() {
  if (!v) {
    $('#warning').textContent = offline ? 'Cannot reach the supervisor. Reconnecting…' : '';
    return;
  }
  const tools = {
    cluster: btn('Resilience lab', 'go:lab', '', 'lab') + btn('New record', 'go:data', 'primary', 'plus'),
    lab: btn('Restore all', 'reset:all', 'primary', 'reload'),
    logs: btn('Verify state', 'run:verify', 'primary', 'check', !!v.Running),
    perf: '<a class="btn" href="/api/reports" download>' + icon('download') + 'Export JSON</a>',
    data: btn('Refresh', 'refresh', '', 'reload')
  };
  const status = offline ? 'Cannot reach the supervisor. Showing the last observation.' : v.Running ? labels[v.Running] + ' in progress…' : !leader ? 'No confirmed leader. Authoritative requests are unavailable.' : '';
  $('#warning').textContent = status;
  $('#live').innerHTML = (offline ? pill('Disconnected', 'off') : pill('Live')) + '<time>' + time(Date.now()) + ' UTC</time>';
  const replace = (el, html) => {
    if (el.dataset.html !== html) {
      el.dataset.html = html;
      el.innerHTML = html
    }
  };
  replace($('#tools'), tools[page]);
  const content = $('#content');
  if (page === 'data') {
    if (!$('#rows')) {
      content.dataset.html = '';
      content.innerHTML = data();
      after = '';
      browse();
      if (pending) {
        editor({
          key: decodeURIComponent(pending.path.slice(3)),
          value: pending.payload?.value,
          revision: pending.payload?.expected
        });
        showResult({
          code: 'ambiguous',
          id: pending.id
        })
      }
    }
    return;
  }
  const scroll = [...content.querySelectorAll('.events,.scroll')].map(x => [x.scrollTop, x.scrollLeft]);
  const focus = document.activeElement.dataset.do;
  replace(content, ({
    cluster,
    lab,
    logs,
    perf
  })[page]());
  content.querySelectorAll('.events,.scroll').forEach((el, i) => {
    if (scroll[i]) {
      el.scrollTop = scroll[i][0];
      el.scrollLeft = scroll[i][1]
    }
  });
  if (focus) document.querySelector('[data-do="' + focus + '"]')?.focus({
    preventScroll: true
  });
}

function route() {
  const hash = location.hash.slice(1);
  page = Object.hasOwn(pages, hash) ? hash : 'cluster';
  $('nav').innerHTML = Object.entries(pages).map(([id, [name]]) => '<a href="#' + id + '" class="' + (page === id ? 'active' : '') + '">' + icon(id) + name + '</a>').join('');
  $('#crumb').innerHTML = '<span>Workspace</span>' + icon('arrow') + '<b>' + pages[page][0] + '</b>';
  $('h1').textContent = pages[page][1];
  document.title = pages[page][1] + ' · QuorumVault';
  window.scrollTo(0, 0);
  render();
}
async function poll() {
  if (loading) return;
  loading = true;
  try {
    const prev = v?.Running;
    const update = await api('status');
    if (!update.Nodes) throw Error();
    v = update;
    leader = v.Nodes.find(n => n.ID === v.Leader);
    if (leader) lastLeader = leader.ID;
    if (prev && !v.Running && v.Runs?.length) toast(labels[prev] + ' · ' + v.Runs[0].Note);
    offline = false;
  } catch {
    offline = true
  } finally {
    loading = false
  }
  render();
}
document.addEventListener('click', async e => {
  const target = e.target.closest('[data-do]');
  if (!target) return;
  const [action, id] = target.dataset.do.split(':');
  try {
    switch (action) {
      case 'go':
        location.hash = id;
        return;
      case 'node': {
        const n = v.Nodes.find(n => n.ID === id);
        detail('<h2>Node ' + id + '</h2><p>Local diagnostics · potentially stale</p>' + fields(n));
        return;
      }
      case 'report': {
        const r = v.Runs[Number(id)];
        const info = Object.entries(r).filter(([, x]) => x && typeof x !== 'object');
        detail('<h2>' + labels[r.Kind] + '</h2>' + fields(Object.fromEntries(info)) + ['Writes', 'Reads'].map(k => r[k].Attempts ? '<h3>' + k + '</h3>' + fields(r[k]) : '').join(''));
        return;
      }
      case 'first':
        after = '';
        return browse();
      case 'next':
        after = next;
        return browse();
      case 'refresh':
        return browse();
      case 'clear':
        editor();
        return;
      case 'edit':
        editor(records[id]);
        $('#key').focus();
        return;
      case 'get':
      case 'cas':
      case 'put':
      case 'delete':
      case 'retry':
      case 'outcome':
        if (operating) return;
        operating = true;
        try {
          await operation(action)
        } finally {
          operating = false
        }
        return;
    }
    const res = await api(action === 'run' ? 'runs/' + id : 'control/' + action + '/' + id, 'POST');
    if (res.code !== 'ok') toast(messages[res.code] || res.code);
    else if (action === 'run') toast(labels[id] + ' started');
    else toast('Control applied · ' + (id === 'all' ? 'cluster' : 'Node ' + id));
    await poll();
  } catch {
    toast('Request unavailable. Check cluster status.')
  }
});
$('#host').textContent = location.host;
addEventListener('hashchange', route);
route();
poll();
setInterval(poll, 500);
