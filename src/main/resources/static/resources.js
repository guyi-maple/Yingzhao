(() => {
  const $ = id => document.getElementById(id);
  const dialog = $('editor'), fields = $('fields'), panel = $('resourceList');
  const endpoint = '/api/resources';
  const button = (text, action) => {
    const b = el('button', text);
    b.type = 'button';
    b.onclick = action;
    return b;
  };
  const input = (value = '', type = 'text') => {
    const node = el('input');
    node.type = type;
    node.value = value;
    return node;
  };
  const label = (title, field) => {
    const row = el('label', title);
    row.append(field);
    return row;
  };
  const checkbox = (title, checked) => {
    const box = input('', 'checkbox');
    box.checked = checked;
    const row = el('label', null, 'check');
    row.append(box, title);
    return {box, row};
  };

  async function save(method, path, data) {
    const response = await fetch(endpoint + path, {
      method, headers: {'Content-Type': 'application/json'}, body: JSON.stringify(data)
    });
    if (!response.ok) {
      const result = await response.json().catch(() => ({}));
      throw Error(result.message || '保存失败，请检查配置和本机管理权限');
    }
  }

  function show(title, submit, action) {
    $('dialogTitle').textContent = title;
    $('formError').textContent = '';
    $('submitResource').textContent = submit;
    $('submitResource').disabled = false;
    fields.replaceChildren();
    $('resourceForm').onsubmit = async event => {
      event.preventDefault();
      $('submitResource').disabled = true;
      try {
        await action();
        dialog.close();
        refreshResources();
      } catch (err) {
        $('formError').textContent = err.message;
      } finally {
        $('submitResource').disabled = false;
      }
    };
    dialog.showModal();
  }

  // Render the exact fields advertised by the selected device capability.
  function parameters(parent, schema, initial, dynamic, locked = []) {
    const readers = [];
    for (const [key, spec] of Object.entries(schema.properties || {})) {
      const required = schema.required?.includes(key);
      const value = initial[key];
      const text = value === undefined ? '' : typeof value === 'string' ? value : JSON.stringify(value);
      const field = input(text);
      field.placeholder = spec.description || spec.type || 'JSON';
      const row = el('div');
      row.append(label(key + (required ? ' *' : ''), field));
      parent.append(row);
      const allow = dynamic && !locked.some(name => name.toLowerCase() === key.toLowerCase());
      const choice = checkbox('调用时填写', allow && dynamic.includes(key));
      if (allow) {
        row.append(choice.row);
        choice.box.onchange = () => field.disabled = choice.box.checked;
        choice.box.onchange();
      }
      readers.push((fixed, allowed) => {
        if (choice.box.checked) return allowed.push(key);
        const raw = field.value;
        if (!raw && required) throw Error('请填写 ' + key);
        if (!raw) return;
        try {
          fixed[key] = spec.type === 'string' ? raw : JSON.parse(raw);
        } catch {
          throw Error(key + ' 需要有效的 JSON 值');
        }
      });
    }
    return () => {
      const fixed = Object.create(null), allowedParams = [];
      for (const read of readers) read(fixed, allowedParams);
      return {fixed, allowedParams};
    };
  }

  // Quotes group literal arguments. Backslashes, variables and operators stay literal.
  function parseCommand(text) {
    if (/[\0\r\n]/.test(text)) throw Error('命令不能包含换行或空字符');
    const argv = [];
    let arg = '', quote = '', started = false;
    for (const ch of text) {
      if (!quote && (ch === ' ' || ch === '\t')) {
        if (started) argv.push(arg);
        arg = '';
        started = false;
        continue;
      }
      started = true;
      if (quote === ch) quote = '';
      else if (!quote && (ch === "'" || ch === '"')) quote = ch;
      else arg += ch;
    }
    if (quote) throw Error('命令中的引号未闭合');
    if (started) argv.push(arg);
    if (!argv[0]?.trim()) throw Error('请填写命令');
    return argv;
  }

  function formatCommand(argv) {
    return argv.map(arg => arg && !/[\s'"]/.test(arg) ? arg :
      "'" + arg.replaceAll("'", "'\"'\"'") + "'").join(' ');
  }

  function commandField(parent, params) {
    const field = el('textarea');
    field.rows = 2;
    field.required = true;
    field.spellcheck = false;
    field.placeholder = 'echo 123456';
    field.value = formatCommand(params?.argv || []);
    parent.append(label('命令 *', field), el('p', params?.program !== undefined ?
      '旧版程序别名已停用，请重新填写完整命令。' :
      '使用程序名或绝对路径。含空格的参数用引号分组，不执行 Shell 语法。命令执行结束后直接返回结果。'));
    return () => ({fixed: {argv: parseCommand(field.value)}});
  }

  function requestFields(parent, cap, definition) {
    const http = cap.protocolId === 'http';
    const old = definition?.operations || [];
    const rule = old.length === 1 ? old[0] : null;
    const initial = {...definition?.openParams, ...rule?.fixed};
    const endpoint = input(http ? initial.baseUrl : initial.url);
    parent.append(label(http ? 'baseUrl *' : 'url *', endpoint));
    const action = el('select');
    if (!http) {
      action.add(new Option('请选择一个动作', ''));
      action.add(new Option('调用工具 · callTool', 'callTool'));
      action.add(new Option('列出工具 · listTools', 'listTools'));
      action.value = initial.operation || rule?.name || '';
      parent.append(label('MCP 动作 *', action));
      if (old.length > 1) parent.append(el('p', '每个资源只能执行一个动作。请为其他动作或工具另建资源。'));
    }
    const detail = el('div');
    parent.append(detail);
    const method = input(initial.method), path = input(initial.path), name = input(initial.name);
    const headers = input(initial.headers ? JSON.stringify(initial.headers) : '');
    const names = el('textarea');
    names.value = (initial.toolNames || []).join('\n');
    const key = http ? 'body' : 'arguments';
    const value = el('textarea');
    value.value = http ? initial.body ?? '' : JSON.stringify(initial.arguments) ?? '';
    const choice = checkbox('调用时填写 ' + key, (initial.allowedParams || rule?.allowedParams || []).includes(key));
    choice.box.onchange = () => value.disabled = choice.box.checked;
    choice.box.onchange();
    action.onchange = () => {
      detail.replaceChildren();
      if (http) detail.append(label('method *', method), label('path *', path), label('headers（JSON 对象）', headers));
      else if (action.value === 'listTools') return detail.append(label('可见工具名（每行一个）*', names));
      else if (action.value === 'callTool') detail.append(label('工具名 *', name));
      else return;
      detail.append(label(http ? 'body（文本）' : 'arguments（JSON 对象）', value), choice.row);
    };
    action.onchange();
    function object(field, title) {
      try {
        const data = JSON.parse(field.value);
        if (data && typeof data === 'object' && !Array.isArray(data)) return data;
      } catch {}
      throw Error(title + ' 需要有效的 JSON 对象');
    }
    return () => {
      const fixed = {allowedParams: []};
      if (http) {
        Object.assign(fixed, {baseUrl: endpoint.value.trim(), method: method.value.trim(), path: path.value.trim()});
        if (headers.value) fixed.headers = object(headers, 'headers');
      } else {
        if (!action.value) throw Error('请选择一个 MCP 动作');
        Object.assign(fixed, {url: endpoint.value.trim(), operation: action.value});
        if (action.value === 'listTools') {
          fixed.toolNames = names.value.split('\n').map(v => v.trim()).filter(Boolean);
          return {fixed};
        }
        fixed.name = name.value.trim();
      }
      if (choice.box.checked) fixed.allowedParams.push(key);
      else if (value.value) fixed[key] = http ? value.value : object(value, key);
      return {fixed};
    };
  }

  function configure(parent, cap, definition) {
    parent.replaceChildren(el('h3', '固定打开参数'));
    const open = ['http', 'mcp'].includes(cap.protocolId) ? requestFields(parent, cap, definition) :
      cap.protocolId === 'cli' ? commandField(parent, definition?.openParams) :
      parameters(parent, cap.open.paramsSchema, definition?.openParams || {});
    if (cap.open.resultSchema) {
      const help = {
        http: '一次 open 发送请求并返回状态码、响应头和响应体，无需关闭会话。',
        mcp: '一次 open 返回可见工具列表或工具调用结果，无需关闭会话。',
        cli: '一次 open 返回标准输出、标准错误和退出码，无需关闭会话。',
        'port-forward': '打开后立即返回会话标识、监听 IP 和端口。使用完毕后关闭会话即可停止转发。'
      };
      parent.append(el('h3', '直接返回'), el('p', help[cap.protocolId]));
    } else parent.append(el('h3', '允许的操作'), el('p', '仅勾选的操作可用。带 * 的参数必须有值或允许调用时填写。'));
    const rules = [];
    for (const direction of ['input', 'output']) {
      for (const op of cap[direction]) {
        const matches = definition?.operations.filter(r => r.direction === direction && r.name === op.operation) || [];
        const group = el('div');
        parent.append(group);
        function add(previous) {
          const block = el('div', null, 'rule');
          const {box, row} = checkbox((direction === 'input' ? '输入 · ' : '输出 · ') + op.operation, !!previous);
          const detail = el('div');
          block.append(row, detail);
          if (op.resultSchema) {
            const keys = Object.keys(op.resultSchema.properties || {});
            detail.append(el('p', '直接返回 · ' + (keys.join('、') || '操作结果')));
          }
          group.append(block);
          box.onchange = () => detail.hidden = !box.checked;
          box.onchange();
          const locked = cap.protocolId.includes('.') ? ['host', 'port', 'url', 'baseUrl', 'path', 'method', 'program', 'command', 'address', 'endpoint'] : [];
          const defaults = cap.protocolId.includes('.') ? [] :
            Object.keys(op.paramsSchema.properties || {}).filter(k => !locked.includes(k));
          const read = parameters(detail, op.paramsSchema, previous?.fixed || {}, previous?.allowedParams || defaults, locked);
          rules.push(() => box.checked && {direction, name: op.operation, ...read()});
        }
        if (matches.length) matches.forEach(add);
        else add();
      }
    }
    const schema = el('details');
    schema.append(el('summary', '查看能力 Schema'), el('pre', JSON.stringify(cap, null, 2)));
    parent.append(schema);
    return () => ({protocolId: cap.protocolId, openParams: open().fixed, operations: rules.map(f => f()).filter(Boolean)});
  }

  async function edit(d) {
    let build;
    const id = input(d?.resourceId), name = input(d?.name), select = el('select'), body = el('div');
    id.pattern = '[a-zA-Z0-9_\\-][a-zA-Z0-9_.\\-]*';
    id.placeholder = '例如 inventory.health';
    id.required = name.required = true;
    id.disabled = !!d;
    show(d ? '编辑资源' : '新建资源', '保存定义', async () => {
      if (!build) throw Error('请选择已上报的通信能力');
      await save(d ? 'PUT' : 'POST', d ? '/' + d.resourceId : '', {
        resourceId: id.value, name: name.value.trim(), ...build()
      });
    });
    fields.append(label('资源标识', id), label('显示名称', name), label('底层通信能力', select), body);
    try {
      const devices = await get('/api/devices');
      const reports = await Promise.all(devices.filter(dev => dev.reportedAt).map(dev => get('/api/devices/' + dev.clientId)));
      const capabilities = [];
      for (const report of reports) {
        for (const cap of report.capabilities || []) {
          if (['http', 'mcp', 'cli', 'port-forward'].includes(cap.protocolId) && !cap.open.resultSchema) continue;
          if (cap.protocolId === 'cli' && cap.open.paramsSchema.properties?.argv?.type !== 'array') continue;
          select.add(new Option(cap.name + ' · ' + cap.protocolId + ' / ' + report.clientId, capabilities.length));
          capabilities.push(cap);
        }
      }
      if (!capabilities.length) throw Error('暂无可用能力，请先连接设备并完成上报。');
      select.selectedIndex = d ? capabilities.findIndex(c => c.protocolId === d.protocolId) : 0;
      select.onchange = () => {
        const cap = capabilities[select.selectedIndex];
        if (cap) build = configure(body, cap, d?.protocolId === cap.protocolId ? d : null);
        else body.replaceChildren(el('p', '原能力暂不可用，请升级客户端并等待设备上报。'));
      };
      select.onchange();
    } catch (err) {
      body.replaceChildren(el('p', err.message));
    }
  }

  async function bind(view) {
    const {definition, bindings, incompatible} = view;
    const boxes = new Map();
    show('绑定设备 · ' + definition.name, '保存绑定', async () => {
      const clientIds = [...boxes].filter(([,box]) => box.checked).map(([id]) => id);
      await save('PUT', '/' + definition.resourceId + '/bindings', {clientIds});
    });
    $('submitResource').disabled = true;
    fields.append(el('p', '勾选设备下发资源，取消勾选将撤销授权并关闭相关会话。'));
    try {
      const online = await get('/api/devices');
      for (const id of new Set([...Object.keys(bindings), ...online.map(d => d.clientId)])) {
        const bound = Object.hasOwn(bindings, id);
        const {row, box} = checkbox(id, bound);
        box.disabled = !bound && Object.hasOwn(incompatible, id);
        row.append(el('small', bound ? bindings[id] : box.disabled ? incompatible[id] : '可绑定'));
        fields.append(row);
        boxes.set(id, box);
      }
      if (!boxes.size) fields.append(el('p', '暂无在线设备'));
      $('submitResource').disabled = !boxes.size;
    } catch {
      fields.append(el('p', '无法加载设备列表，请稍后重试。'));
    }
  }

  function render(view) {
    const d = view.definition;
    const row = el('div', null, 'resource');
    const title = el('div');
    title.append(el('b', d.name), el('p', d.resourceId));
    const states = el('div');
    for (const [id, status] of Object.entries(view.bindings)) {
      states.append(el('div', id + ' · ' + status, status === '已生效' ? 'active' : ''));
    }
    if (view.needsConfirmation) states.replaceChildren(el('p', '请编辑并重新保存，确认直接返回结果'));
    else if (!states.childElementCount) states.textContent = '未绑定';
    const actions = el('div');
    actions.append(button('绑定设备', () => bind(view)), button('编辑', () => edit(d)), button('删除', () => {
      show('删除资源', '确认删除', () => save('DELETE', '/' + d.resourceId));
      fields.append(el('p', '将删除「' + d.name + '」并撤销所有设备上的相关授权。'));
    }));
    row.append(title, el('code', d.protocolId), states, actions);
    return row;
  }

  let timer, generation = 0, previous;
  async function refreshResources() {
    const current = ++generation;
    clearTimeout(timer);
    try {
      const data = await get(endpoint);
      if (current !== generation) return;
      const snapshot = JSON.stringify(data);
      if (snapshot !== previous) panel.replaceChildren(...(data.length ? data.map(render) : [el('p', '暂无资源。新建资源后可绑定到支持该能力的设备。')]));
      previous = snapshot;
      $('addResource').disabled = false;
    } catch (err) {
      previous = undefined;
      panel.replaceChildren(el('p', err.message === '403' ? '请在平台主机上通过 localhost 访问资源管理。' : '资源同步失败，正在重试'));
      $('addResource').disabled = true;
    } finally {
      if (current === generation) timer = setTimeout(refreshResources, 3000);
    }
  }
  $('addResource').onclick = () => edit();
  $('cancel').onclick = () => dialog.close();
  refreshResources();
})();
