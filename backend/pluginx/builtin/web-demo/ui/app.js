/* 网页面板示例脚本: 通过宿主注入的 window.termlink 调用插件后端与宿主能力。 */
(function () {
  'use strict';

  var api = window.termlink;
  var $ = function (id) { return document.getElementById(id); };
  var notes = [];

  function setStatus(text, kind) {
    var el = $('status');
    el.textContent = text;
    el.className = kind || '';
  }

  function errText(err) {
    if (!err) return '未知错误';
    return err.message || String(err);
  }

  /** ---------- 上下文与主题 ---------- */
  function renderTheme(theme) {
    $('ctx-theme').textContent = theme === 'dark' ? '深色（dark）' : '浅色（light）';
  }

  api.context().then(function (ctx) {
    $('ctx-meta').textContent = (ctx.pluginName || ctx.pluginId) + ' v' + (ctx.pluginVersion || '');
    $('ctx-plugin').textContent = ctx.pluginId + (ctx.pluginVersion ? ' v' + ctx.pluginVersion : '');
    $('ctx-panel').textContent = ctx.panelId;
    renderTheme(ctx.theme);
    setStatus('已连接宿主', 'ok');
  }).catch(function (e) {
    setStatus('连接宿主失败: ' + errText(e), 'err');
  });

  // 主题变量由 SDK 写入 documentElement, CSS 变量自动生效; 这里只更新文字说明。
  api.onTheme(function (theme) { renderTheme(theme); });

  /** ---------- 调用插件后端 ---------- */
  function callBackend(method, params) {
    var out = $('echo-output');
    out.textContent = '调用中…';
    return api.call(method, params).then(function (res) {
      if (res && res.ok === false) {
        out.textContent = '失败: ' + (res.message || res.error || '未知错误');
        setStatus('后端调用失败', 'err');
        return;
      }
      out.textContent = JSON.stringify(res, null, 2);
      setStatus(res.message || '调用完成', 'ok');
    }).catch(function (e) {
      out.textContent = '调用异常: ' + errText(e);
      setStatus('后端调用异常', 'err');
    });
  }

  $('btn-echo').addEventListener('click', function () {
    callBackend('demo.echo', {text: $('echo-input').value});
  });
  $('btn-info').addEventListener('click', function () {
    callBackend('demo.info', {});
  });

  /** ---------- 宿主私有存储便签 ---------- */
  function renderNotes() {
    var ul = $('notes');
    ul.innerHTML = '';
    if (!notes.length) {
      var empty = document.createElement('li');
      empty.className = 'empty';
      empty.textContent = '暂无便签，保存一条试试';
      ul.appendChild(empty);
      return;
    }
    notes.forEach(function (n, idx) {
      var li = document.createElement('li');
      var txt = document.createElement('span');
      txt.className = 'note-text';
      txt.textContent = (n && n.text) || '';
      var time = document.createElement('span');
      time.className = 'note-time';
      time.textContent = (n && n.time) || '';
      var del = document.createElement('button');
      del.className = 'note-del';
      del.title = '删除便签';
      del.textContent = '×';
      del.addEventListener('click', function () { removeNote(idx); });
      li.appendChild(txt);
      li.appendChild(time);
      li.appendChild(del);
      ul.appendChild(li);
    });
  }

  function persistNotes() {
    return api.hostCall('storage', 'set', {key: 'notes', value: notes});
  }

  function loadNotes() {
    api.hostCall('storage', 'get', {key: 'notes'}).then(function (r) {
      notes = r && Array.isArray(r.value) ? r.value : [];
      renderNotes();
    }).catch(function (e) {
      setStatus('读取便签失败: ' + errText(e), 'err');
      renderNotes();
    });
  }

  function removeNote(idx) {
    notes.splice(idx, 1);
    persistNotes().then(function () {
      renderNotes();
      setStatus('已删除便签', 'ok');
    }).catch(function (e) {
      setStatus('删除失败: ' + errText(e), 'err');
    });
  }

  $('btn-note-save').addEventListener('click', function () {
    var input = $('note-input');
    var text = input.value.trim();
    if (!text) {
      setStatus('请先输入便签内容', 'err');
      return;
    }
    notes.push({text: text, time: new Date().toLocaleString()});
    persistNotes().then(function () {
      input.value = '';
      renderNotes();
      setStatus('便签已保存到插件私有存储', 'ok');
    }).catch(function (e) {
      setStatus('保存失败: ' + errText(e), 'err');
    });
  });
  $('note-input').addEventListener('keydown', function (ev) {
    if (ev.key === 'Enter') $('btn-note-save').click();
  });
  loadNotes();

  /** ---------- 宿主文件对话框与提示 ---------- */
  function showFile(text) {
    $('file-output').textContent = text;
  }

  $('btn-pick').addEventListener('click', function () {
    showFile('正在选择文件…');
    api.pickTextFile({title: '选择文本文件', extensions: ['txt', 'json', 'md', 'log']}).then(function (f) {
      if (!f) {
        showFile('已取消选择');
        setStatus('已取消选择文件');
        return;
      }
      var content = f.content || '';
      showFile('已读取: ' + f.name + '（' + content.length + ' 字符）\n\n' +
        content.slice(0, 400) + (content.length > 400 ? '\n…（已截断预览）' : ''));
      setStatus('已读取文件 ' + f.name, 'ok');
    }).catch(function (e) {
      showFile('读取失败: ' + errText(e));
      setStatus('读取文件失败', 'err');
    });
  });

  $('btn-save').addEventListener('click', function () {
    var content = 'TermLink 网页面板示例\n保存时间: ' + new Date().toLocaleString() +
      '\n\n' + $('echo-input').value;
    showFile('正在选择保存位置…');
    api.saveTextFile({title: '保存示例文本', defaultName: 'termlink-webdemo.txt', content: content}).then(function (p) {
      if (!p) {
        showFile('已取消保存');
        setStatus('已取消保存');
        return;
      }
      showFile('已保存到: ' + p);
      setStatus('文本已保存', 'ok');
    }).catch(function (e) {
      showFile('保存失败: ' + errText(e));
      setStatus('保存文件失败', 'err');
    });
  });

  $('btn-notify').addEventListener('click', function () {
    api.notify('这是来自网页面板的宿主提示', 'success').then(function () {
      setStatus('已请求宿主提示', 'ok');
    }).catch(function (e) {
      setStatus('提示失败: ' + errText(e), 'err');
    });
  });

  /** ---------- 权限校验演示 ---------- */
  $('btn-denied').addEventListener('click', function () {
    var out = $('denied-output');
    out.textContent = '调用中…';
    api.hostCall('sessions', 'list', {}).then(function (r) {
      out.textContent = '未预期地调用成功: ' + JSON.stringify(r);
      setStatus('权限校验异常', 'err');
    }).catch(function (e) {
      out.textContent = '宿主已拒绝: ' + errText(e) + '\n（可在插件日志中查看 [audit] 审计记录）';
      setStatus('权限校验生效: 未授权能力已被拒绝', 'ok');
    });
  });
})();
