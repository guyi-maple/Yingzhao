const list = document.querySelector('#devices');
const statusLabel = document.querySelector('#status');
const empty = document.querySelector('#empty');
const clock = new Intl.DateTimeFormat('zh-CN', {timeStyle: 'medium', hour12: false});
const timestamp = new Intl.DateTimeFormat('zh-CN', {dateStyle: 'medium', timeStyle: 'medium', hour12: false});
const rows = new Map();
let selected;

function el(tag, text, className) {
  const node = document.createElement(tag);
  if (text != null) node.textContent = text;
  if (className) node.className = className;
  return node;
}

async function get(url) {
  const res = await fetch(url, {cache: 'no-store'});
  if (!res.ok) throw Error(res.status);
  return res.json();
}

function operations(title, items) {
  const span = el('span');
  span.append(el('small', title), items.map(item => item.operation).join('、') || '—');
  return span;
}

function capability(cap) {
  const item = el('details');
  const heading = el('summary', null, 'row');
  heading.append(el('code', cap.protocolId), el('b', cap.name),
    operations('输入', cap.input), operations('输出', cap.output));
  const {open, close, input, output} = cap;
  item.append(heading, el('pre', JSON.stringify({open, close, input, output}, null, 2)));
  return item;
}

async function show(row) {
  const device = row.device;
  const panel = row.panel;
  panel.replaceChildren(el('p', '正在读取能力…'));
  try {
    const detail = await get('/api/devices/' + encodeURIComponent(device.clientId));
    if (row.device !== device || selected !== row) return;
    const caps = detail.capabilities;
    if (!caps?.length) {
      panel.replaceChildren(el('p', caps ? '设备已上报，当前无可用能力' : '等待首次上报'));
    } else {
      panel.replaceChildren(el('h2', '设备能力'), ...caps.map(capability));
    }
  } catch {
    if (row.device === device) panel.replaceChildren(el('p', '无法读取能力，请重新展开'));
  }
}

function createRow(id) {
  const group = el('section');
  const button = el('button', null, 'row device');
  const panel = el('div', null, 'detail');
  const row = {group, button, panel};
  panel.hidden = true;
  button.setAttribute('aria-expanded', 'false');
  button.onclick = () => {
    if (selected) {
      selected.panel.hidden = true;
      selected.button.setAttribute('aria-expanded', 'false');
    }
    selected = selected === row ? null : row;
    if (selected) {
      button.setAttribute('aria-expanded', 'true');
      panel.hidden = false;
      show(row);
    }
  };
  group.append(button, panel);
  list.append(group);
  rows.set(id, row);
  return row;
}

async function refresh() {
  try {
    const devices = await get('/api/devices');
    const ids = new Set(devices.map(d => d.clientId));
    for (const [id, row] of rows) {
      if (ids.has(id)) continue;
      if (selected === row) selected = null;
      row.group.remove();
      rows.delete(id);
    }
    for (const device of devices) {
      const row = rows.get(device.clientId) || createRow(device.clientId);
      if (row.device?.connectedAt === device.connectedAt && row.device.reportedAt === device.reportedAt) continue;
      row.device = device;
      row.button.replaceChildren(el('b', device.clientId),
        el('span', timestamp.format(new Date(device.connectedAt))),
        el('span', device.reportedAt ? timestamp.format(new Date(device.reportedAt)) : '等待首次上报'),
        el('span', device.capabilityCount ?? '—'));
      if (selected === row) show(row);
    }
    document.querySelector('#count').textContent = devices.length;
    document.querySelector('#updated').textContent = '更新于 ' + clock.format(new Date());
    empty.hidden = devices.length > 0;
    statusLabel.className = '';
    statusLabel.textContent = '自动同步中';
  } catch {
    statusLabel.className = 'error';
    statusLabel.textContent = '同步失败，正在重试';
  } finally {
    setTimeout(refresh, 3000);
  }
}
refresh();
