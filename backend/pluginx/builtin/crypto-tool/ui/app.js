/* 加解密工具网页面板脚本: 通过宿主注入的 window.termlink 调用原生后端与宿主能力。 */
(function () {
  'use strict';

  var api = window.termlink;
  var $ = function (id) { return document.getElementById(id); };

  /* ---------------- 全局状态 ---------------- */

  var S = {
    algos: [],          // 算法目录(meta.catalog)
    algoMap: {},        // id -> 算法定义
    folders: [],        // 配置文件夹列表
    configs: [],        // 配置列表
    currentId: '',      // 当前已保存配置的 ID(新建时为 '')
    draft: { name: '', folderId: '', algorithm: '', params: {} },
    activeFolderId: '', // 当前选中的文件夹(新建文件夹/配置的父目录)
    collapsed: {},      // 文件夹折叠状态 folderId -> true
    filter: '',         // 左侧过滤关键字
    showSecrets: false, // 是否显示敏感参数明文
    formFields: {},     // 字段 key -> {def, wrap, control}
    busy: false,        // 运算中标记
    dirty: false,       // 编辑区是否有未保存修改
    resultFormat: ''    // 当前结果区内容的格式(hex/base64/base64url/utf8)
  };

  // 结果格式显示名: 用于结果区格式标签与状态提示。
  var FORMAT_LABEL = {
    hex: 'Hex',
    base64: 'Base64',
    base64url: 'Base64 URL-safe',
    utf8: 'UTF-8 文本'
  };

  var FAMILY_LABEL = {
    symmetric: '对称加密',
    asymmetric: '非对称加密',
    digest: '摘要与消息认证',
    kdf: '密钥派生',
    codec: '编码转换'
  };
  var FAMILY_ORDER = ['symmetric', 'asymmetric', 'digest', 'kdf', 'codec'];

  /* ---------------- 通用工具 ---------------- */

  function cloneParams(obj) {
    if (!obj || typeof obj !== 'object') return {};
    try { return JSON.parse(JSON.stringify(obj)); } catch (e) { return {}; }
  }

  function errText(err) {
    if (!err) return '未知错误';
    return err.message || String(err);
  }

  function setStatus(text, kind) {
    var el = $('status');
    if (!el) return;
    el.textContent = text;
    el.className = kind || '';
  }

  /** 记录当前结果区内容的格式, 并更新结果区格式标签; 空值表示清空/未知。 */
  function setResultFormat(fmt) {
    S.resultFormat = fmt && FORMAT_LABEL[fmt] ? fmt : '';
    var tag = $('output-format-tag');
    if (!tag) return;
    if (S.resultFormat) {
      tag.textContent = FORMAT_LABEL[S.resultFormat];
      tag.className = 'tag';
    } else {
      tag.textContent = '';
      tag.className = 'tag hidden';
    }
  }

  /** 调用插件后端方法; 业务失败(ok=false)转成异常抛出。 */
  function callPlugin(method, params) {
    return api.call(method, params || {}).then(function (res) {
      res = res || {};
      if (res.ok === false) {
        var err = new Error(res.message || res.error || '操作失败');
        err.business = true;
        throw err;
      }
      return res;
    });
  }

  function writeClipboard(text) {
    return api.hostCall('clipboard', 'write', { text: String(text == null ? '' : text) });
  }

  function findAlgo(id) {
    return S.algoMap[id] || null;
  }

  function findConfig(id) {
    for (var i = 0; i < S.configs.length; i++) {
      if (S.configs[i].id === id) return S.configs[i];
    }
    return null;
  }

  function findFolder(id) {
    for (var i = 0; i < S.folders.length; i++) {
      if (S.folders[i].id === id) return S.folders[i];
    }
    return null;
  }

  /** 文件夹完整路径文本(用于提示)。 */
  function folderPath(id) {
    if (!id) return '根目录';
    var map = {};
    S.folders.forEach(function (f) { map[f.id] = f; });
    var parts = [];
    var cur = map[id];
    var guard = 0;
    while (cur && guard++ < 50) {
      parts.unshift(cur.name || '未命名');
      cur = map[cur.parentId || ''];
    }
    return parts.length ? parts.join(' / ') : '根目录';
  }

  function sortByOrder(a, b) {
    var d = (a.sortOrder || 0) - (b.sortOrder || 0);
    if (d !== 0) return d;
    var t = String(a.createdAt || '').localeCompare(String(b.createdAt || ''));
    if (t !== 0) return t;
    return String(a.name || '').localeCompare(String(b.name || ''), 'zh-CN');
  }

  function actionLabel(alg, action) {
    switch (action) {
      case 'encrypt': return '加密';
      case 'decrypt': return '解密';
      case 'hash': return (alg && alg.id === 'hmac') ? '计算 HMAC' : '计算摘要';
      case 'sign': return '签名';
      case 'verify': return '验签';
      case 'generateKey': return '生成密钥';
      case 'deriveKey': return '派生密钥';
      case 'encode': return '编码';
      case 'decode': return '解码';
    }
    return action;
  }

  function actionTitle(action) {
    switch (action) {
      case 'encrypt': return '使用当前配置参数加密输入文本，结果默认输出 Hex';
      case 'decrypt': return '自动识别输入密文格式（Hex / Base64 / Base64 URL-safe）并解密为文本';
      case 'hash': return '计算输入文本的摘要/认证码，结果默认输出 Hex';
      case 'sign': return '使用私钥对输入文本签名，结果默认输出 Hex';
      case 'verify': return '使用公钥校验输入文本与签名是否匹配';
      case 'generateKey': return '生成新的密钥或密钥对并回填到参数';
      case 'deriveKey': return '根据当前参数派生密钥，结果默认输出 Hex';
      case 'encode': return '把输入文本编码为 Hex（结果区可再转换为 Base64 等）';
      case 'decode': return '自动识别输入编码格式（Hex / Base64 / Base64 URL-safe）并解码为文本';
    }
    return action;
  }

  /* ---------------- 页内可拖动弹窗 ---------------- */

  var modalState = { resolve: null, opts: null };

  function openModal(opts) {
    return new Promise(function (resolve) {
      modalState.resolve = resolve;
      modalState.opts = opts || {};
      var o = modalState.opts;
      $('modal-title').textContent = o.title || '提示';
      var msg = $('modal-message');
      msg.textContent = o.message || '';
      msg.style.display = o.message ? '' : 'none';
      var inp = $('modal-input');
      if (o.input) {
        inp.style.display = '';
        inp.value = o.input.value || '';
        inp.placeholder = o.input.placeholder || '';
      } else {
        inp.style.display = 'none';
        inp.value = '';
      }
      var ta = $('modal-textarea');
      if (o.textarea) {
        ta.style.display = '';
        ta.value = o.textarea.value || '';
        ta.placeholder = o.textarea.placeholder || '';
      } else {
        ta.style.display = 'none';
        ta.value = '';
      }
      $('modal-cancel').style.display = o.showCancel === false ? 'none' : '';
      $('modal-ok').textContent = o.okText || '确定';
      // 复位拖动位置
      var box = $('modal-box');
      box.style.position = '';
      box.style.left = '';
      box.style.top = '';
      box.style.margin = '';
      $('modal-mask').classList.remove('hidden');
      setTimeout(function () {
        if (o.input) { inp.focus(); inp.select(); }
        else if (o.textarea) ta.focus();
        else $('modal-ok').focus();
      }, 0);
    });
  }

  function closeModal(value) {
    var resolve = modalState.resolve;
    modalState.resolve = null;
    $('modal-mask').classList.add('hidden');
    if (resolve) resolve(value);
  }

  function submitModal() {
    var o = modalState.opts || {};
    var value = true;
    if (o.textarea) value = $('modal-textarea').value;
    else if (o.input) value = $('modal-input').value;
    closeModal(value);
  }

  var modalDrag = null;

  function bindModal() {
    $('modal-x').addEventListener('click', function () { closeModal(null); });
    $('modal-cancel').addEventListener('click', function () { closeModal(null); });
    $('modal-ok').addEventListener('click', submitModal);

    $('modal-head').addEventListener('mousedown', function (ev) {
      if (ev.target && ev.target.id === 'modal-x') return;
      var box = $('modal-box');
      var rect = box.getBoundingClientRect();
      box.style.position = 'fixed';
      box.style.left = rect.left + 'px';
      box.style.top = rect.top + 'px';
      box.style.margin = '0';
      modalDrag = { dx: ev.clientX - rect.left, dy: ev.clientY - rect.top };
      ev.preventDefault();
    });
    document.addEventListener('mousemove', function (ev) {
      if (!modalDrag) return;
      var box = $('modal-box');
      var maxX = Math.max(0, window.innerWidth - box.offsetWidth);
      var maxY = Math.max(0, window.innerHeight - 44);
      var x = Math.min(Math.max(0, ev.clientX - modalDrag.dx), maxX);
      var y = Math.min(Math.max(0, ev.clientY - modalDrag.dy), maxY);
      box.style.left = x + 'px';
      box.style.top = y + 'px';
    });
    document.addEventListener('mouseup', function () { modalDrag = null; });

    document.addEventListener('keydown', function (ev) {
      if ($('modal-mask').classList.contains('hidden')) return;
      if (ev.key === 'Escape') {
        ev.preventDefault();
        closeModal(null);
        return;
      }
      if (ev.key === 'Enter') {
        var ta = $('modal-textarea');
        var useTextarea = ta.style.display !== 'none';
        if (useTextarea && !(ev.ctrlKey || ev.metaKey)) return;
        ev.preventDefault();
        submitModal();
      }
    });
  }

  /* ---------------- 保存/切换前的未保存确认 ---------------- */

  function guardDirty() {
    if (!S.dirty) return Promise.resolve(true);
    return openModal({
      title: '放弃未保存修改',
      message: '当前配置有未保存的修改，继续操作将丢弃这些修改，确定继续吗？',
      okText: '放弃修改'
    }).then(function (v) { return v !== null; });
  }

  /* ---------------- 配置树渲染 ---------------- */

  function renderTree() {
    var box = $('tree');
    box.innerHTML = '';
    var filter = (S.filter || '').trim().toLowerCase();
    if (filter) {
      renderFilteredTree(box, filter);
      return;
    }
    var foldersByParent = {};
    var configsByFolder = {};
    S.folders.forEach(function (f) {
      var p = f.parentId || '';
      (foldersByParent[p] = foldersByParent[p] || []).push(f);
    });
    S.configs.forEach(function (c) {
      var p = c.folderId || '';
      (configsByFolder[p] = configsByFolder[p] || []).push(c);
    });

    var rootFolders = (foldersByParent[''] || []).slice().sort(sortByOrder);
    var rootConfigs = (configsByFolder[''] || []).slice().sort(sortByOrder);

    function renderFolder(f, depth) {
      box.appendChild(buildFolderRow(f, depth, foldersByParent, configsByFolder));
      if (S.collapsed[f.id]) return;
      var subs = (foldersByParent[f.id] || []).slice().sort(sortByOrder);
      subs.forEach(function (sf) { renderFolder(sf, depth + 1); });
      var cfgs = (configsByFolder[f.id] || []).slice().sort(sortByOrder);
      cfgs.forEach(function (c) { box.appendChild(buildConfigRow(c, depth + 1, '')); });
    }

    rootFolders.forEach(function (f) { renderFolder(f, 0); });
    rootConfigs.forEach(function (c) { box.appendChild(buildConfigRow(c, 0, '')); });

    if (!rootFolders.length && !rootConfigs.length) {
      var empty = document.createElement('div');
      empty.className = 'tree-empty';
      empty.textContent = S.folders.length || S.configs.length
        ? '暂无可见配置，展开文件夹查看'
        : '暂无配置，点击上方「＋配置」或「＋文件夹」开始';
      box.appendChild(empty);
    }
  }

  function renderFilteredTree(box, filter) {
    var list = S.configs.filter(function (c) {
      return String(c.name || '').toLowerCase().indexOf(filter) >= 0;
    });
    if (!list.length) {
      var empty = document.createElement('div');
      empty.className = 'tree-empty';
      empty.textContent = '没有匹配的配置';
      box.appendChild(empty);
      return;
    }
    list.slice().sort(sortByOrder).forEach(function (c) {
      box.appendChild(buildConfigRow(c, 0, folderPath(c.folderId || '')));
    });
  }

  function addOp(parent, text, title, handler, danger) {
    var b = document.createElement('button');
    b.className = 'op' + (danger ? ' del' : '');
    b.textContent = text;
    b.title = title;
    b.addEventListener('click', function (ev) {
      ev.stopPropagation();
      handler(ev);
    });
    parent.appendChild(b);
  }

  function buildFolderRow(f, depth, foldersByParent, configsByFolder) {
    var row = document.createElement('div');
    row.className = 'tree-row folder-row' + (S.activeFolderId === f.id ? ' active' : '');
    row.style.paddingLeft = (4 + depth * 12) + 'px';
    row.draggable = true;

    var collapsed = !!S.collapsed[f.id];
    var caret = document.createElement('span');
    caret.className = 'tree-caret';
    caret.textContent = collapsed ? '▸' : '▾';
    row.appendChild(caret);

    var icon = document.createElement('span');
    icon.className = 'tree-icon';
    icon.textContent = '▤';
    row.appendChild(icon);

    var name = document.createElement('span');
    name.className = 'tree-name';
    name.textContent = f.name || '未命名文件夹';
    name.title = f.name || '';
    row.appendChild(name);

    var directCount = (configsByFolder[f.id] || []).length;
    if (directCount > 0) {
      var sub = document.createElement('span');
      sub.className = 'tree-sub';
      sub.textContent = String(directCount);
      row.appendChild(sub);
    }

    var ops = document.createElement('span');
    ops.className = 'tree-ops';
    addOp(ops, '＋', '在此文件夹新建配置', function () {
      S.activeFolderId = f.id;
      guardDirty().then(function (ok) { if (ok) newConfig(f.id); });
    });
    addOp(ops, '✎', '重命名文件夹', function () { renameFolder(f); });
    addOp(ops, '×', '删除文件夹', function () { deleteFolder(f); }, true);
    row.appendChild(ops);

    caret.addEventListener('click', function (ev) {
      ev.stopPropagation();
      S.collapsed[f.id] = !S.collapsed[f.id];
      renderTree();
    });
    row.addEventListener('click', function () {
      S.activeFolderId = f.id;
      S.collapsed[f.id] = !S.collapsed[f.id];
      renderTree();
    });

    // 拖拽移动配置/文件夹到该文件夹
    row.addEventListener('dragstart', function (ev) {
      ev.stopPropagation();
      setDragData(ev, 'folder', f.id);
    });
    row.addEventListener('dragover', function (ev) {
      var dt = ev.dataTransfer;
      if (!dt) return;
      if (hasFiles(dt)) return;
      ev.preventDefault();
      row.classList.add('drop-target');
    });
    row.addEventListener('dragleave', function () {
      row.classList.remove('drop-target');
    });
    row.addEventListener('drop', function (ev) {
      row.classList.remove('drop-target');
      var dt = ev.dataTransfer;
      if (!dt) return;
      if (hasFiles(dt)) {
        ev.preventDefault();
        ev.stopPropagation();
        handleDroppedFile(dt.files[0]);
        return;
      }
      var data = readDragData(ev);
      if (!data) return;
      ev.preventDefault();
      ev.stopPropagation();
      S.collapsed[f.id] = false;
      moveItem(data, f.id);
    });

    return row;
  }

  function buildConfigRow(c, depth, extraSub) {
    var row = document.createElement('div');
    row.className = 'tree-row' + (c.id === S.currentId ? ' active' : '');
    row.style.paddingLeft = (4 + depth * 12 + 16) + 'px';
    row.draggable = true;

    var icon = document.createElement('span');
    icon.className = 'tree-icon';
    icon.textContent = '◇';
    row.appendChild(icon);

    var name = document.createElement('span');
    name.className = 'tree-name';
    name.textContent = c.name || '未命名配置';
    name.title = c.name || '';
    row.appendChild(name);

    var alg = findAlgo(c.algorithm);
    var subText = alg ? alg.Name : (c.algorithm || '');
    if (extraSub) subText = extraSub + ' · ' + subText;
    if (subText) {
      var sub = document.createElement('span');
      sub.className = 'tree-sub';
      sub.textContent = subText;
      sub.title = subText;
      row.appendChild(sub);
    }

    var ops = document.createElement('span');
    ops.className = 'tree-ops';
    addOp(ops, '✎', '重命名配置', function () { renameConfigFromTree(c); });
    addOp(ops, '×', '删除配置', function () { deleteConfigFromTree(c); }, true);
    row.appendChild(ops);

    row.addEventListener('click', function () {
      if (c.id === S.currentId) return;
      guardDirty().then(function (ok) {
        if (ok) selectConfig(c.id);
      });
    });
    row.addEventListener('dragstart', function (ev) {
      ev.stopPropagation();
      setDragData(ev, 'config', c.id);
    });

    return row;
  }

  /* ---------------- 拖拽辅助 ---------------- */

  var DRAG_MIME = 'application/x-termlink-crypto';

  function hasFiles(dt) {
    if (!dt || !dt.types) return false;
    for (var i = 0; i < dt.types.length; i++) {
      if (dt.types[i] === 'Files') return true;
    }
    return false;
  }

  function setDragData(ev, kind, id) {
    if (!ev.dataTransfer) return;
    ev.dataTransfer.effectAllowed = 'move';
    var payload = JSON.stringify({ kind: kind, id: id });
    try { ev.dataTransfer.setData(DRAG_MIME, payload); } catch (e) {}
    try { ev.dataTransfer.setData('text/plain', payload); } catch (e) {}
  }

  function readDragData(ev) {
    var dt = ev.dataTransfer;
    if (!dt) return null;
    var raw = '';
    try { raw = dt.getData(DRAG_MIME) || dt.getData('text/plain') || ''; } catch (e) { raw = ''; }
    if (!raw) return null;
    try {
      var obj = JSON.parse(raw);
      if (obj && (obj.kind === 'config' || obj.kind === 'folder') && obj.id) return obj;
    } catch (e) {}
    return null;
  }

  function moveItem(data, folderId) {
    if (data.kind === 'config') {
      var cfg = findConfig(data.id);
      if (cfg && (cfg.folderId || '') === (folderId || '')) return;
      callPlugin('configs.move', { id: data.id, folderId: folderId || '' }).then(function (res) {
        applyStore(res.state || {});
        var moved = res.state && res.state.config;
        if (moved && moved.id === S.currentId) {
          S.draft.folderId = moved.folderId || '';
          renderFolderSelect();
        }
        setStatus(res.message || '已移动配置', 'ok');
      }).catch(function (e) { setStatus(errText(e), 'err'); });
      return;
    }
    if (data.kind === 'folder') {
      if (data.id === folderId) return;
      var f = findFolder(data.id);
      if (f && (f.parentId || '') === (folderId || '')) return;
      callPlugin('folders.move', { id: data.id, parentId: folderId || '' }).then(function (res) {
        applyStore(res.state || {});
        setStatus(res.message || '已移动文件夹', 'ok');
      }).catch(function (e) { setStatus(errText(e), 'err'); });
    }
  }

  /* ---------------- 存储状态同步 ---------------- */

  function applyStore(state) {
    if (state) {
      if (Array.isArray(state.folders)) S.folders = state.folders;
      if (Array.isArray(state.configs)) S.configs = state.configs;
    }
    renderTree();
    renderFolderSelect();
  }

  /* ---------------- 文件夹下拉框 ---------------- */

  function folderOptionsFlat() {
    var byParent = {};
    S.folders.forEach(function (f) {
      var p = f.parentId || '';
      (byParent[p] = byParent[p] || []).push(f);
    });
    var out = [];
    var seen = {};
    function walk(pid, depth) {
      var list = (byParent[pid] || []).slice().sort(sortByOrder);
      list.forEach(function (f) {
        if (seen[f.id]) return;
        seen[f.id] = true;
        out.push({ id: f.id, name: f.name || '未命名', depth: depth });
        walk(f.id, depth + 1);
      });
    }
    walk('', 0);
    return out;
  }

  function renderFolderSelect() {
    var sel = $('cfg-folder');
    if (!sel) return;
    var cur = S.draft.folderId || '';
    sel.innerHTML = '';
    var rootOpt = document.createElement('option');
    rootOpt.value = '';
    rootOpt.textContent = '（根目录）';
    sel.appendChild(rootOpt);
    folderOptionsFlat().forEach(function (f) {
      var opt = document.createElement('option');
      opt.value = f.id;
      opt.textContent = '　'.repeat(f.depth) + (f.depth > 0 ? '└ ' : '') + f.name;
      sel.appendChild(opt);
    });
    sel.value = cur;
    if (sel.value !== cur) {
      // 目标文件夹已不存在, 回退到根目录
      sel.value = '';
      S.draft.folderId = '';
    }
  }

  function ensureFolderSelectValue() {
    var sel = $('cfg-folder');
    if (!sel) return;
    sel.value = S.draft.folderId || '';
    if (sel.value !== (S.draft.folderId || '')) {
      sel.value = '';
      S.draft.folderId = '';
    }
  }

  /* ---------------- 算法下拉框 ---------------- */

  function renderAlgoSelect() {
    var sel = $('cfg-algo');
    sel.innerHTML = '';
    var groups = {};
    S.algos.forEach(function (a) {
      (groups[a.family] = groups[a.family] || []).push(a);
    });
    var order = FAMILY_ORDER.filter(function (fam) { return groups[fam] && groups[fam].length; });
    Object.keys(groups).forEach(function (fam) {
      if (order.indexOf(fam) < 0 && groups[fam].length) order.push(fam);
    });
    order.forEach(function (fam) {
      var og = document.createElement('optgroup');
      og.label = FAMILY_LABEL[fam] || fam;
      groups[fam].forEach(function (a) {
        var opt = document.createElement('option');
        opt.value = a.id;
        opt.textContent = a.name || a.id;
        og.appendChild(opt);
      });
      sel.appendChild(og);
    });
  }

  /* ---------------- 配置编辑区 ---------------- */

  function ensureAlgorithmParams() {
    var alg = findAlgo(S.draft.algorithm);
    if (!alg) return;
    var p = S.draft.params || {};
    (alg.fields || []).forEach(function (f) {
      var v = p[f.key];
      if (f.type === 'select') {
        var s = v === undefined || v === null ? '' : String(v);
        var valid = (f.options || []).some(function (o) { return o.value === s; });
        if (!valid) {
          if (f.default !== undefined && f.default !== null && String(f.default) !== '') s = String(f.default);
          else if (f.options && f.options.length) s = f.options[0].value;
          else s = '';
        }
        p[f.key] = s;
      } else if (f.type === 'number') {
        if (v === undefined || v === null || v === '') {
          if (f.default !== undefined && f.default !== null) p[f.key] = Number(f.default);
          else p[f.key] = '';
        }
      } else if (f.type === 'checkbox') {
        if (v === undefined || v === null) p[f.key] = f.default === true;
      } else {
        if (v === undefined || v === null) {
          p[f.key] = f.default !== undefined && f.default !== null ? String(f.default) : '';
        } else if (v === '' && f.default !== undefined && f.default !== null && String(f.default) !== '') {
          p[f.key] = String(f.default);
        }
      }
    });
    S.draft.params = p;
  }

  function isFieldVisible(f, params) {
    if (!f.whenKey) return true;
    var v = params[f.whenKey];
    v = v === undefined || v === null ? '' : String(v);
    if (f.whenIn && f.whenIn.length && f.whenIn.indexOf(v) < 0) return false;
    if (f.whenNotIn && f.whenNotIn.length && f.whenNotIn.indexOf(v) >= 0) return false;
    return true;
  }

  function updateVisibility() {
    Object.keys(S.formFields).forEach(function (key) {
      var item = S.formFields[key];
      item.wrap.classList.toggle('hidden', !isFieldVisible(item.def, S.draft.params));
    });
  }

  function setParam(key, value) {
    S.draft.params[key] = value;
    var item = S.formFields[key];
    if (!item) return;
    var el = item.control;
    if (item.def.type === 'checkbox') el.checked = !!value;
    else el.value = value === undefined || value === null ? '' : String(value);
  }

  function renderForm() {
    var alg = findAlgo(S.draft.algorithm);
    var box = $('cfg-form');
    box.innerHTML = '';
    S.formFields = {};
    if (!alg) return;
    var fields = alg.fields || [];
    if (!fields.length) {
      var tip = document.createElement('div');
      tip.className = 'algo-desc';
      tip.textContent = '该算法无需额外参数，直接选择动作处理输入即可。';
      box.appendChild(tip);
      return;
    }
    fields.forEach(function (f) {
      var wrap = document.createElement('div');
      wrap.className = 'form-field';
      var label = document.createElement('label');
      label.className = 'field-label';
      label.textContent = f.label || f.key;
      wrap.appendChild(label);

      var val = S.draft.params[f.key];
      var control;
      if (f.type === 'select') {
        control = document.createElement('select');
        (f.options || []).forEach(function (o) {
          var opt = document.createElement('option');
          opt.value = o.value;
          opt.textContent = o.label;
          control.appendChild(opt);
        });
        control.value = val === undefined || val === null ? '' : String(val);
        if (!control.value && control.options.length) control.value = control.options[0].value;
        control.addEventListener('change', function () {
          S.draft.params[f.key] = control.value;
          S.dirty = true;
          updateVisibility();
        });
      } else if (f.type === 'textarea') {
        control = document.createElement('textarea');
        control.rows = 3;
        control.spellcheck = false;
        control.value = val === undefined || val === null ? '' : String(val);
        if (f.mono) control.className = 'mono';
        if (f.placeholder) control.placeholder = f.placeholder;
        control.addEventListener('input', function () {
          S.draft.params[f.key] = control.value;
          S.dirty = true;
        });
      } else if (f.type === 'number') {
        control = document.createElement('input');
        control.type = 'number';
        if (f.min) control.min = f.min;
        if (f.max) control.max = f.max;
        control.value = val !== undefined && val !== null && val !== '' ? String(val) : '';
        if (f.placeholder) control.placeholder = f.placeholder;
        control.addEventListener('input', function () {
          S.draft.params[f.key] = control.value === '' ? '' : Number(control.value);
          S.dirty = true;
        });
      } else if (f.type === 'checkbox') {
        control = document.createElement('input');
        control.type = 'checkbox';
        control.checked = !!val;
        control.addEventListener('change', function () {
          S.draft.params[f.key] = control.checked;
          S.dirty = true;
        });
      } else {
        control = document.createElement('input');
        control.type = (f.secret && !S.showSecrets) ? 'password' : 'text';
        control.spellcheck = false;
        control.autocomplete = 'off';
        control.value = val === undefined || val === null ? '' : String(val);
        if (f.mono) control.className = 'mono';
        if (f.placeholder) control.placeholder = f.placeholder;
        control.addEventListener('input', function () {
          S.draft.params[f.key] = control.value;
          S.dirty = true;
        });
      }
      wrap.appendChild(control);
      if (f.hint) {
        var hint = document.createElement('div');
        hint.className = 'hint';
        hint.textContent = f.hint;
        wrap.appendChild(hint);
      }
      S.formFields[f.key] = { def: f, wrap: wrap, control: control };
      box.appendChild(wrap);
    });
    updateVisibility();
  }

  /** 从当前表单控件收集算法参数。 */
  function collectParams() {
    var alg = findAlgo(S.draft.algorithm);
    var out = cloneParams(S.draft.params);
    if (!alg) return out;
    (alg.fields || []).forEach(function (f) {
      var item = S.formFields[f.key];
      if (!item || !item.control) return;
      var el = item.control;
      if (f.type === 'checkbox') out[f.key] = !!el.checked;
      else if (f.type === 'number') out[f.key] = el.value === '' ? '' : Number(el.value);
      else out[f.key] = el.value;
    });
    return out;
  }

  function renderActions() {
    var alg = findAlgo(S.draft.algorithm);
    var box = $('run-actions');
    box.innerHTML = '';
    if (!alg) {
      $('sig-block').style.display = 'none';
      return;
    }
    var actions = alg.actions || [];
    actions.forEach(function (action, idx) {
      var btn = document.createElement('button');
      btn.className = 'btn' + (idx === 0 ? ' primary' : '');
      btn.textContent = actionLabel(alg, action);
      btn.title = actionTitle(action);
      btn.addEventListener('click', function () { runAction(action); });
      box.appendChild(btn);
    });
    $('sig-block').style.display = actions.indexOf('verify') >= 0 ? '' : 'none';
  }

  function updateTags() {
    var tag = $('cfg-state-tag');
    if (S.currentId) {
      tag.textContent = '已保存';
      tag.className = 'tag success';
    } else {
      tag.textContent = '新建';
      tag.className = 'tag';
    }
    var alg = findAlgo(S.draft.algorithm);
    $('run-algo-tag').textContent = alg
      ? ((S.draft.name || '未命名配置') + ' · ' + alg.Name)
      : '';
  }

  function renderEditor() {
    var alg = findAlgo(S.draft.algorithm);
    if (!alg && S.algos.length) {
      alg = S.algos[0];
      S.draft.algorithm = alg.id;
    }
    $('cfg-name').value = S.draft.name || '';
    ensureFolderSelectValue();
    $('cfg-algo').value = S.draft.algorithm;
    $('algo-desc').textContent = alg ? (alg.Description || '') : '';
    renderForm();
    renderActions();
    updateTags();
  }

  /* ---------------- 配置加载与新建 ---------------- */

  function hideVerify() {
    var banner = $('verify-banner');
    banner.className = 'verify-banner hidden';
    banner.textContent = '';
  }

  function loadConfig(cfg) {
    S.currentId = cfg.id || '';
    S.draft = {
      name: cfg.name || '',
      folderId: cfg.folderId || '',
      algorithm: cfg.algorithm || (S.algos[0] && S.algos[0].id) || '',
      params: cloneParams(cfg.params || {})
    };
    ensureAlgorithmParams();
    S.dirty = false;
    S.activeFolderId = cfg.folderId || '';
    renderEditor();
    renderTree();
    hideVerify();
    $('output-text').value = '';
    setResultFormat('');
  }

  function newConfig(folderId, silent) {
    S.currentId = '';
    var algId = S.draft.algorithm;
    if (!findAlgo(algId)) algId = S.algos[0] ? S.algos[0].id : '';
    S.draft = {
      name: '',
      folderId: typeof folderId === 'string' ? folderId : (S.activeFolderId || ''),
      algorithm: algId,
      params: {}
    };
    ensureAlgorithmParams();
    S.dirty = false;
    // 签名格式默认 Hex; 输入固定按文本处理, 结果默认格式由动作决定
    $('sig-format').value = 'hex';
    $('output-text').value = '';
    setResultFormat('');
    hideVerify();
    renderEditor();
    renderTree();
    if (!silent) setStatus('已新建配置，请填写配置名称与参数后保存', 'ok');
  }

  function selectConfig(id) {
    callPlugin('configs.load', { id: id }).then(function (res) {
      applyStore(res.state || {});
      var cfg = res.state && res.state.config;
      if (cfg) {
        loadConfig(cfg);
        setStatus(res.message || '已加载配置', 'ok');
      }
    }).catch(function (e) {
      setStatus(errText(e), 'err');
    });
  }

  function switchAlgorithm(id) {
    var alg = findAlgo(id);
    if (!alg) return;
    var old = collectParams();
    var next = {};
    (alg.fields || []).forEach(function (f) {
      if (old[f.key] !== undefined && old[f.key] !== null && old[f.key] !== '') {
        next[f.key] = old[f.key];
      }
    });
    S.draft.algorithm = id;
    S.draft.params = next;
    ensureAlgorithmParams();
    S.dirty = true;
    $('cfg-algo').value = id;
    $('algo-desc').textContent = alg.Description || '';
    renderForm();
    renderActions();
    updateTags();
    hideVerify();
  }

  /* ---------------- 保存/删除/导出/分享 ---------------- */

  function doSaveConfig(name, asNew) {
    var payload = {
      id: asNew ? '' : S.currentId,
      name: name,
      algorithm: S.draft.algorithm,
      folderId: $('cfg-folder').value || '',
      params: collectParams()
    };
    callPlugin('configs.save', { config: payload }).then(function (res) {
      applyStore(res.state || {});
      var cfg = res.state && res.state.config;
      if (cfg) {
        S.currentId = cfg.id;
        S.draft = {
          name: cfg.name,
          folderId: cfg.folderId || '',
          algorithm: cfg.algorithm,
          params: cloneParams(cfg.params)
        };
        S.activeFolderId = cfg.folderId || '';
        S.dirty = false;
        ensureAlgorithmParams();
        renderEditor();
        renderTree();
      }
      setStatus(res.message || '已保存配置', 'ok');
    }).catch(function (e) {
      setStatus(errText(e), 'err');
    });
  }

  function saveConfig(asNew) {
    if (asNew) {
      openModal({
        title: '另存为',
        message: '请输入新配置名称',
        input: {
          value: S.draft.name ? S.draft.name + ' 副本' : '',
          placeholder: '最多 60 个字符'
        },
        okText: '保存'
      }).then(function (v) {
        if (v === null) return;
        var n = String(v).trim();
        if (!n) { setStatus('配置名称不能为空', 'err'); return; }
        doSaveConfig(n, true);
      });
      return;
    }
    var name = ($('cfg-name').value || '').trim();
    if (!name) {
      setStatus('请输入配置名称', 'err');
      $('cfg-name').focus();
      return;
    }
    doSaveConfig(name, false);
  }

  function deleteCurrentConfig() {
    if (!S.currentId) {
      setStatus('当前配置尚未保存，无需删除', 'warn');
      return;
    }
    var cfg = findConfig(S.currentId);
    var name = cfg ? cfg.name : (S.draft.name || '');
    openModal({
      title: '删除配置',
      message: '确定删除配置“' + name + '”吗？此操作不可恢复。',
      okText: '删除'
    }).then(function (v) {
      if (v === null) return;
      callPlugin('configs.delete', { id: S.currentId }).then(function (res) {
        applyStore(res.state || {});
        newConfig('', true);
        setStatus(res.message || '已删除配置', 'ok');
      }).catch(function (e) { setStatus(errText(e), 'err'); });
    });
  }

  function exportCurrent() {
    if (!S.currentId) {
      setStatus('请先保存配置后再导出', 'warn');
      return;
    }
    callPlugin('configs.export', { id: S.currentId }).then(function (res) {
      var f = res.file;
      if (!f || !f.content) throw new Error('导出结果为空');
      return api.saveTextFile({
        title: '导出配置',
        defaultName: f.name || 'termlink-crypto-config.json',
        content: f.content
      }).then(function (path) {
        if (path) setStatus('已导出到: ' + path, 'ok');
        else setStatus('已取消导出', 'warn');
      });
    }).catch(function (e) { setStatus(errText(e), 'err'); });
  }

  function shareCurrent() {
    if (!S.currentId) {
      setStatus('请先保存配置后再分享', 'warn');
      return;
    }
    callPlugin('configs.share', { id: S.currentId }).then(function (res) {
      if (!res.clipboard) throw new Error('未生成分享码');
      return writeClipboard(res.clipboard).then(function () {
        setStatus(res.message || '分享码已复制到剪贴板', 'ok');
      });
    }).catch(function (e) {
      setStatus('分享失败: ' + errText(e), 'err');
    });
  }

  function handleImportResult(res) {
    applyStore(res.state || {});
    var cfg = res.state && res.state.config;
    if (cfg) {
      loadConfig(cfg);
    }
    S.dirty = false;
    setStatus(res.message || '导入完成', 'ok');
  }

  function importFromFile() {
    api.pickTextFile({
      title: '选择配置文件',
      extensions: ['json']
    }).then(function (f) {
      if (!f) return;
      return callPlugin('configs.import', {
        file: { name: f.name || 'config.json', content: f.content || '' }
      }).then(handleImportResult);
    }).catch(function (e) { setStatus('导入失败: ' + errText(e), 'err'); });
  }

  function importFromShare() {
    openModal({
      title: '导入分享码',
      message: '粘贴分享码（以 TLCRYPTO1: 开头）',
      textarea: { value: '', placeholder: 'TLCRYPTO1:...' },
      okText: '导入'
    }).then(function (v) {
      if (v === null) return;
      var text = String(v).trim();
      if (!text) { setStatus('请粘贴分享码', 'err'); return; }
      callPlugin('configs.importShare', { text: text }).then(handleImportResult)
        .catch(function (e) { setStatus('导入分享码失败: ' + errText(e), 'err'); });
    });
  }

  /* ---------------- 文件夹操作 ---------------- */

  function createFolder(parentId) {
    openModal({
      title: '新建文件夹',
      message: '上级目录: ' + folderPath(parentId || ''),
      input: { value: '', placeholder: '文件夹名称（最多 60 个字符）' },
      okText: '创建'
    }).then(function (v) {
      if (v === null) return;
      var name = String(v).trim();
      if (!name) { setStatus('文件夹名称不能为空', 'err'); return; }
      callPlugin('folders.create', { name: name, parentId: parentId || '' }).then(function (res) {
        var folder = res.state && res.state.folder;
        if (folder) {
          S.activeFolderId = folder.id;
          if (parentId) S.collapsed[parentId] = false;
        }
        applyStore(res.state || {});
        renderTree();
        setStatus(res.message || '已新建文件夹', 'ok');
      }).catch(function (e) { setStatus(errText(e), 'err'); });
    });
  }

  function renameFolder(f) {
    openModal({
      title: '重命名文件夹',
      input: { value: f.name || '', placeholder: '最多 60 个字符' },
      okText: '保存'
    }).then(function (v) {
      if (v === null) return;
      var name = String(v).trim();
      if (!name) { setStatus('文件夹名称不能为空', 'err'); return; }
      callPlugin('folders.rename', { id: f.id, name: name }).then(function (res) {
        applyStore(res.state || {});
        setStatus(res.message || '已重命名文件夹', 'ok');
      }).catch(function (e) { setStatus(errText(e), 'err'); });
    });
  }

  function deleteFolder(f) {
    openModal({
      title: '删除文件夹',
      message: '确定删除文件夹“' + f.name + '”吗？其中的配置与子文件夹将移动到上级目录，不会删除数据。',
      okText: '删除'
    }).then(function (v) {
      if (v === null) return;
      callPlugin('folders.delete', { id: f.id }).then(function (res) {
        if (S.activeFolderId === f.id) S.activeFolderId = '';
        applyStore(res.state || {});
        if (S.currentId) {
          var cur = null;
          S.configs.forEach(function (c) { if (c.id === S.currentId) cur = c; });
          if (cur && (S.draft.folderId || '') === f.id) {
            S.draft.folderId = cur.folderId || '';
            renderFolderSelect();
          }
        } else if (S.draft.folderId === f.id) {
          S.draft.folderId = '';
          renderFolderSelect();
        }
        setStatus(res.message || '已删除文件夹', 'ok');
      }).catch(function (e) { setStatus(errText(e), 'err'); });
    });
  }

  function renameConfigFromTree(c) {
    openModal({
      title: '重命名配置',
      input: { value: c.name || '', placeholder: '最多 60 个字符' },
      okText: '保存'
    }).then(function (v) {
      if (v === null) return;
      var name = String(v).trim();
      if (!name) { setStatus('配置名称不能为空', 'err'); return; }
      callPlugin('configs.rename', { id: c.id, name: name }).then(function (res) {
        applyStore(res.state || {});
        if (c.id === S.currentId) {
          var cfg = res.state && res.state.config;
          if (cfg) {
            S.draft.name = cfg.name;
            $('cfg-name').value = cfg.name;
            updateTags();
          }
        }
        setStatus(res.message || '已重命名配置', 'ok');
      }).catch(function (e) { setStatus(errText(e), 'err'); });
    });
  }

  function deleteConfigFromTree(c) {
    openModal({
      title: '删除配置',
      message: '确定删除配置“' + c.name + '”吗？此操作不可恢复。',
      okText: '删除'
    }).then(function (v) {
      if (v === null) return;
      callPlugin('configs.delete', { id: c.id }).then(function (res) {
        var wasCurrent = c.id === S.currentId;
        applyStore(res.state || {});
        if (wasCurrent) newConfig('', true);
        setStatus(res.message || '已删除配置', 'ok');
      }).catch(function (e) { setStatus(errText(e), 'err'); });
    });
  }

  /* ---------------- 运算执行 ---------------- */

  function runAction(action) {
    var alg = findAlgo(S.draft.algorithm);
    if (!alg) { setStatus('请先选择算法', 'err'); return; }
    if (S.busy) return;

    var params = collectParams();
    S.draft.params = params;
    var isGen = action === 'generateKey';
    var isDecryptLike = action === 'decrypt' || action === 'decode';
    var inputText = $('input-text').value || '';
    // 输入始终按文本处理; 解密/解码时由后端自动识别输入是 Hex / Base64 / Base64 URL-safe / 文本。
    var inputFmt = isDecryptLike ? 'auto' : 'utf8';
    // 输出默认格式: 解密/解码输出 UTF-8 文本, 加密/摘要/签名/编码等输出 Hex。
    // 需要其他格式时, 运算完成后用结果区下方的「结果转换」即可。
    var outputFmt = isDecryptLike ? 'utf8' : 'hex';

    var req = {
      action: action,
      algorithm: alg.id,
      params: params,
      input: isGen ? '' : inputText,
      inputFormat: isGen ? 'utf8' : inputFmt,
      outputFormat: outputFmt,
      signature: action === 'verify' ? ($('sig-text').value || '') : '',
      signatureFormat: $('sig-format').value || 'hex'
    };

    setBusy(true);
    hideVerify();
    setStatus('处理中…', '');

    requestRun(req, action, alg).catch(function (e) {
      hideVerify();
      setStatus(errText(e), 'err');
    }).then(function () {
      setBusy(false);
    });
  }

  /** 提交运算请求; 解密/解码默认输出文本失败(二进制结果非合法 UTF-8)时自动回退 Hex 输出。 */
  function requestRun(req, action, alg) {
    return callPlugin('crypto.run', req).then(function (res) {
      handleRunResult(res, action, alg, false);
    }).catch(function (e) {
      var msg = errText(e);
      if (req.outputFormat === 'utf8' && msg.indexOf('不是合法 UTF-8 文本') >= 0) {
        var retryReq = cloneParams(req);
        retryReq.outputFormat = 'hex';
        return callPlugin('crypto.run', retryReq).then(function (res) {
          handleRunResult(res, action, alg, true);
        });
      }
      throw e;
    });
  }

  function setBusy(busy) {
    S.busy = busy;
    var btns = document.querySelectorAll('#run-actions button, #convert-row button');
    for (var i = 0; i < btns.length; i++) btns[i].disabled = busy;
  }

  function handleRunResult(res, action, alg, binaryFallback) {
    var st = res.state || {};
    if (action === 'verify') {
      var valid = st.valid === true;
      var banner = $('verify-banner');
      banner.className = 'verify-banner ' + (valid ? 'ok' : 'bad');
      banner.textContent = valid
        ? '✔ 验签通过'
        : '✘ 验签失败：签名与数据或公钥不匹配';
      $('output-text').value = '';
      setResultFormat('');
      setStatus(res.message || (valid ? '验签通过' : '验签失败'), valid ? 'ok' : 'err');
      return;
    }
    hideVerify();
    if (action === 'generateKey') {
      var filled = false;
      var outText = '';
      if (typeof st.key === 'string' && st.key) {
        setParam('key', st.key);
        if (st.keyFormat) setParam('keyFormat', st.keyFormat);
        outText = st.key;
        filled = true;
      }
      if (typeof st.publicKey === 'string' && st.publicKey) {
        setParam('publicKey', st.publicKey);
        outText = st.publicKey;
        filled = true;
      }
      if (typeof st.privateKey === 'string' && st.privateKey) {
        setParam('privateKey', st.privateKey);
        if (!outText) outText = st.privateKey;
        filled = true;
      }
      // SM2/对称密钥按 keyFormat(hex/base64)输出; RSA/EC 生成 PEM 文本, 标记为 UTF-8 文本。
      var keyFmt = (st.keyFormat && FORMAT_LABEL[st.keyFormat]) ? st.keyFormat : 'utf8';
      $('output-text').value = outText;
      setResultFormat(keyFmt);
      updateVisibility();
      S.dirty = true;
      setStatus((res.message || '密钥生成完成') + (filled ? '，已回填到配置参数' : ''), 'ok');
      return;
    }
    var out = typeof st.output === 'string' ? st.output : '';
    var outFmt = st.outputFormat || (action === 'decrypt' || action === 'decode' ? 'utf8' : 'hex');
    $('output-text').value = out;
    setResultFormat(outFmt);
    var msg = res.message || '运算完成';
    if (binaryFallback) {
      msg += '（结果不是合法 UTF-8 文本，已按 Hex 显示，可在下方转换为 Base64 等格式）';
    }
    setStatus(msg, 'ok');
  }

  /** 把结果区当前内容从当前格式转换为目标格式(复用后端 codec 编码能力)。 */
  function convertOutput(targetFmt) {
    if (S.busy) return;
    var text = $('output-text').value || '';
    if (!text) { setStatus('输出区为空', 'warn'); return; }
    var curFmt = S.resultFormat || 'hex';
    if (!FORMAT_LABEL[targetFmt]) return;
    if (curFmt === targetFmt) {
      setStatus('结果已经是 ' + FORMAT_LABEL[targetFmt] + ' 格式', 'warn');
      return;
    }
    setBusy(true);
    callPlugin('crypto.run', {
      action: 'encode',
      algorithm: 'codec',
      params: {},
      input: text,
      inputFormat: curFmt,
      outputFormat: targetFmt
    }).then(function (res) {
      var st = res.state || {};
      var out = typeof st.output === 'string' ? st.output : '';
      $('output-text').value = out;
      setResultFormat(st.outputFormat || targetFmt);
      setStatus('结果已由 ' + FORMAT_LABEL[curFmt] + ' 转换为 ' + FORMAT_LABEL[targetFmt], 'ok');
    }).catch(function (e) {
      setStatus('转换失败: ' + errText(e), 'err');
    }).then(function () {
      setBusy(false);
    });
  }

  /* ---------------- 输入输出区操作 ---------------- */

  function pasteToInput() {
    api.hostCall('clipboard', 'read', {}).then(function (r) {
      var text = (r && typeof r.text === 'string') ? r.text : '';
      if (!text) { setStatus('剪贴板为空', 'warn'); return; }
      $('input-text').value = text;
      setStatus('已从剪贴板粘贴 ' + text.length + ' 字符', 'ok');
    }).catch(function (e) { setStatus('读取剪贴板失败: ' + errText(e), 'err'); });
  }

  function copyOutput() {
    var text = $('output-text').value || '';
    if (!text) { setStatus('输出区为空', 'warn'); return; }
    writeClipboard(text).then(function () {
      setStatus('结果已复制到剪贴板', 'ok');
    }).catch(function (e) { setStatus('复制失败: ' + errText(e), 'err'); });
  }

  /* ---------------- 文件拖入 ---------------- */

  function readFileText(file) {
    return new Promise(function (resolve, reject) {
      var reader = new FileReader();
      reader.onload = function () { resolve(String(reader.result || '')); };
      reader.onerror = function () { reject(new Error('读取文件失败')); };
      reader.readAsText(file, 'utf-8');
    });
  }

  function handleDroppedFile(file) {
    if (!file) return;
    if (!/\.json$/i.test(file.name || '')) {
      setStatus('仅支持拖入 .json 配置文件到左侧，文本文件可拖入输入区', 'warn');
      return;
    }
    readFileText(file).then(function (text) {
      return callPlugin('configs.import', {
        file: { name: file.name, content: text }
      }).then(handleImportResult);
    }).catch(function (e) { setStatus('导入失败: ' + errText(e), 'err'); });
  }

  /* ---------------- 事件绑定 ---------------- */

  function bindStaticEvents() {
    $('btn-new-config').addEventListener('click', function () {
      var target = S.activeFolderId || '';
      guardDirty().then(function (ok) {
        if (!ok) return;
        newConfig(target);
      });
    });
    $('btn-new-folder').addEventListener('click', function () {
      createFolder(S.activeFolderId || '');
    });
    $('tree-search').addEventListener('input', function () {
      S.filter = this.value || '';
      renderTree();
    });
    $('btn-import-file').addEventListener('click', importFromFile);
    $('btn-import-share').addEventListener('click', importFromShare);

    $('cfg-name').addEventListener('input', function () {
      S.draft.name = this.value || '';
      S.dirty = true;
      updateTags();
    });
    $('cfg-folder').addEventListener('change', function () {
      S.draft.folderId = this.value || '';
      S.activeFolderId = S.draft.folderId;
      S.dirty = true;
    });
    $('cfg-algo').addEventListener('change', function () {
      switchAlgorithm(this.value);
    });
    $('show-secrets').addEventListener('change', function () {
      S.draft.params = collectParams();
      S.showSecrets = !!this.checked;
      renderForm();
    });

    $('btn-save').addEventListener('click', function () { saveConfig(false); });
    $('btn-save-as').addEventListener('click', function () { saveConfig(true); });
    $('btn-export').addEventListener('click', exportCurrent);
    $('btn-share').addEventListener('click', shareCurrent);
    $('btn-delete').addEventListener('click', deleteCurrentConfig);

    $('btn-paste').addEventListener('click', pasteToInput);
    $('btn-clear-input').addEventListener('click', function () {
      $('input-text').value = '';
      setStatus('已清空输入', 'ok');
    });
    $('btn-copy-output').addEventListener('click', copyOutput);
    $('btn-upper').addEventListener('click', function () {
      var el = $('output-text');
      if (!el.value) return;
      el.value = el.value.toUpperCase();
      setStatus('已转为大写', 'ok');
    });
    $('btn-clear-output').addEventListener('click', function () {
      $('output-text').value = '';
      setResultFormat('');
      hideVerify();
    });
    $('btn-use-output').addEventListener('click', function () {
      var out = $('output-text').value || '';
      if (!out) { setStatus('输出区为空', 'warn'); return; }
      $('input-text').value = out;
      setStatus('已把结果作为下一次输入（加密等按文本处理，解密/解码会自动识别 Hex / Base64）', 'ok');
    });
    $('btn-use-output-sig').addEventListener('click', function () {
      var out = $('output-text').value || '';
      if (!out) { setStatus('输出区为空', 'warn'); return; }
      $('sig-text').value = out;
      var fmt = S.resultFormat || 'hex';
      $('sig-format').value = (fmt === 'base64' || fmt === 'base64url') ? fmt : 'hex';
      setStatus('已把输出作为待验证签名，并同步签名格式为 ' + FORMAT_LABEL[$('sig-format').value], 'ok');
    });
    var convertBtns = document.querySelectorAll('#convert-row [data-convert]');
    for (var ci = 0; ci < convertBtns.length; ci++) {
      (function (btn) {
        btn.addEventListener('click', function () {
          convertOutput(btn.getAttribute('data-convert'));
        });
      })(convertBtns[ci]);
    }

    // 左侧配置树: 支持拖入 .json 文件或内部拖拽到根目录
    var tree = $('tree');
    tree.addEventListener('dragover', function (ev) {
      if (ev.dataTransfer) ev.preventDefault();
    });
    tree.addEventListener('drop', function (ev) {
      var dt = ev.dataTransfer;
      if (!dt) return;
      if (hasFiles(dt)) {
        ev.preventDefault();
        ev.stopPropagation();
        handleDroppedFile(dt.files[0]);
        return;
      }
      var data = readDragData(ev);
      if (!data) return;
      ev.preventDefault();
      moveItem(data, '');
    });

    // 输入区支持拖入文本文件
    var inputArea = $('input-text');
    inputArea.addEventListener('dragover', function (ev) {
      if (ev.dataTransfer && hasFiles(ev.dataTransfer)) ev.preventDefault();
    });
    inputArea.addEventListener('drop', function (ev) {
      var dt = ev.dataTransfer;
      if (!dt || !dt.files || !dt.files.length) return;
      ev.preventDefault();
      ev.stopPropagation();
      var file = dt.files[0];
      readFileText(file).then(function (text) {
        inputArea.value = text;
        setStatus('已读取文件: ' + file.name + '（' + text.length + ' 字符）', 'ok');
      }).catch(function (e) { setStatus(errText(e), 'err'); });
    });

    // 防止文件拖到页面其他位置时浏览器直接打开文件
    window.addEventListener('dragover', function (ev) {
      if (ev.dataTransfer && hasFiles(ev.dataTransfer)) ev.preventDefault();
    });
    window.addEventListener('drop', function (ev) {
      if (ev.dataTransfer && ev.dataTransfer.files && ev.dataTransfer.files.length) ev.preventDefault();
    });
  }

  /* ---------------- 初始化 ---------------- */

  function init() {
    bindModal();
    bindStaticEvents();
    api.context().then(function (ctx) {
      if (ctx && ctx.pluginName) document.title = ctx.pluginName;
    }).catch(function () {});

    Promise.all([
      callPlugin('meta.catalog', {}),
      callPlugin('configs.list', {})
    ]).then(function (results) {
      var cat = results[0] || {};
      var list = results[1] || {};
      S.algos = (cat.state && Array.isArray(cat.state.algorithms)) ? cat.state.algorithms : [];
      S.algoMap = {};
      S.algos.forEach(function (a) { S.algoMap[a.id] = a; });
      renderAlgoSelect();

      var st = list.state || {};
      S.folders = Array.isArray(st.folders) ? st.folders : [];
      S.configs = Array.isArray(st.configs) ? st.configs : [];

      S.draft.algorithm = S.algos.length ? S.algos[0].id : '';
      if (S.configs.length) {
        var first = S.configs.slice().sort(sortByOrder)[0];
        loadConfig(first);
      } else {
        ensureAlgorithmParams();
        renderEditor();
      }
      applyStore(st);
      setStatus('就绪', 'ok');
    }).catch(function (e) {
      setStatus('初始化失败: ' + errText(e), 'err');
    });
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();
