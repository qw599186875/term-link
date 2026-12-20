// TermLink 内嵌 JS 插件示例后端（goja 引擎，无需 Python）。
//
// 约定：
//   - 使用 tl.register(method, handler) 注册方法；handler 接收 params 对象
//     （{ state: 面板状态, prompt: 输入框文本, file: 文本文件, extra: 附加参数 }）；
//   - 返回统一结果对象 { ok, message, error, state, clipboard, file }；
//   - 宿主能力通过 tl.storage / tl.clipboard / tl.sessions 或 tl.hostCall(cap, method, params) 调用，
//     未授权的调用会抛出异常（可用 try/catch 捕获）；
//   - console.log / tl.log 写入插件独立日志。

var NOTES_KEY = "notes";
var MAX_NOTE_NAME = 40;

/** 数字补零（两位）。 */
function pad2(n) {
  return n < 10 ? "0" + n : "" + n;
}

/** 当前时间文本（YYYY-MM-DD HH:mm:ss）。 */
function nowText() {
  var d = new Date();
  return (
    d.getFullYear() + "-" + pad2(d.getMonth() + 1) + "-" + pad2(d.getDate()) +
    " " + pad2(d.getHours()) + ":" + pad2(d.getMinutes()) + ":" + pad2(d.getSeconds())
  );
}

/** 按 Unicode 码点拆分字符串（避免把代理对拆成两个字符）。 */
function charsOf(str) {
  var out = [];
  for (var i = 0; i < str.length; i++) {
    var code = str.charCodeAt(i);
    if (code >= 0xd800 && code <= 0xdbff && i + 1 < str.length) {
      out.push(str.substr(i, 2));
      i++;
    } else {
      out.push(str.charAt(i));
    }
  }
  return out;
}

/** 计算字符串的 UTF-8 字节数。 */
function utf8Length(str) {
  var bytes = 0;
  for (var i = 0; i < str.length; i++) {
    var code = str.charCodeAt(i);
    if (code < 0x80) {
      bytes += 1;
    } else if (code < 0x800) {
      bytes += 2;
    } else if (code >= 0xd800 && code <= 0xdbff && i + 1 < str.length) {
      var next = str.charCodeAt(i + 1);
      if (next >= 0xdc00 && next <= 0xdfff) {
        bytes += 4;
        i++;
      } else {
        bytes += 3;
      }
    } else {
      bytes += 3;
    }
  }
  return bytes;
}

/** 取待处理文本：兼容面板状态 params.state.text 与 AI 工具直接传 params.text（非字符串按空串处理）。 */
function stateText(params) {
  if (params && typeof params.text === "string") return params.text;
  var st = params && params.state;
  var v = st && st.text;
  return typeof v === "string" ? v : "";
}

/** 生成文本统计信息（多行文本）。 */
function statsText(text) {
  var chars = charsOf(text);
  var nonSpace = 0;
  var cjk = 0;
  var words = 0;
  var inWord = false;
  for (var i = 0; i < chars.length; i++) {
    var ch = chars[i];
    if (!/\s/.test(ch)) nonSpace++;
    if (/[\u3400-\u4dbf\u4e00-\u9fff]/.test(ch)) {
      cjk++;
      inWord = false;
    } else if (/[A-Za-z0-9_]/.test(ch)) {
      if (!inWord) {
        words++;
        inWord = true;
      }
    } else {
      inWord = false;
    }
  }
  var lines = text === "" ? 0 : text.split(/\r\n|\r|\n/).length;
  return [
    "字符数（含空白）：" + chars.length,
    "字符数（不含空白）：" + nonSpace,
    "汉字数：" + cjk,
    "英文/数字单词数：" + words,
    "行数：" + lines,
    "UTF-8 字节数：" + utf8Length(text),
  ].join("\n");
}

/** 从插件私有存储读取便签数组（容错: 非数组返回空列表）。 */
function loadNotes() {
  var v = tl.storage.get(NOTES_KEY);
  return Array.isArray(v) ? v : [];
}

/** 把内部便签记录转换给列表展示的字段。 */
function noteItems(notes) {
  return notes.map(function (n) {
    return {
      id: n.id,
      name: n.name,
      updatedAt: n.updatedAt,
      lengthLabel: charsOf(n.content || "").length + " 字",
    };
  });
}

/** 按便签名称查找下标（找不到返回 -1）。 */
function findNoteByName(notes, name) {
  for (var i = 0; i < notes.length; i++) {
    if (notes[i].name === name) return i;
  }
  return -1;
}

/** 按便签 id 查找下标（找不到返回 -1）。 */
function findNoteIndex(notes, id) {
  if (!id) return -1;
  for (var i = 0; i < notes.length; i++) {
    if (notes[i].id === id) return i;
  }
  return -1;
}

/** 读取当前选中项（不存在时回退到第一项，空列表返回空串）。 */
function resolveSelected(notes, selected) {
  if (findNoteIndex(notes, selected) >= 0) return selected;
  return notes.length ? notes[0].id : "";
}

// ---------- 方法注册 ----------

tl.register("text.stats", function (params) {
  var text = stateText(params);
  if (!text) {
    return { ok: false, message: "请先输入要统计的文本" };
  }
  return {
    ok: true,
    message: "统计完成（" + charsOf(text).length + " 个字符）",
    state: { result: statsText(text) },
  };
});

tl.register("text.reverse", function (params) {
  var text = stateText(params);
  if (!text) {
    return { ok: false, message: "请先输入要反转的文本" };
  }
  var chars = charsOf(text);
  var reversed = chars.slice().reverse().join("");
  return {
    ok: true,
    message: "已反转 " + chars.length + " 个字符",
    state: { result: reversed },
  };
});

tl.register("text.clear", function (_params) {
  return {
    ok: true,
    message: "已清空输入与结果",
    state: { text: "", result: "" },
  };
});

tl.register("result.copy", function (params) {
  var st = params && params.state;
  var result = st && typeof st.result === "string" ? st.result : "";
  if (!result) {
    return { ok: false, message: "暂无可复制的结果" };
  }
  tl.clipboard.write(result);
  return { ok: true, message: "结果已复制到剪贴板" };
});

tl.register("notes.list", function (params) {
  var st = params && params.state;
  var notes = loadNotes();
  return {
    ok: true,
    state: {
      notes: noteItems(notes),
      selectedNote: resolveSelected(notes, st && st.selectedNote),
    },
  };
});

tl.register("notes.save", function (params) {
  // 面板经 prompt 输入便签名；AI 工具直接传 params.name。
  var rawName = "";
  if (params && typeof params.name === "string") {
    rawName = params.name;
  } else if (params && typeof params.prompt === "string") {
    rawName = params.prompt;
  }
  var name = rawName.replace(/^\s+|\s+$/g, "");
  if (!name) {
    return { ok: false, message: "请输入便签名称" };
  }
  if (charsOf(name).length > MAX_NOTE_NAME) {
    return { ok: false, message: "便签名称不能超过 " + MAX_NOTE_NAME + " 个字符" };
  }
  var text = stateText(params);
  if (!text) {
    return { ok: false, message: "请先输入文本再保存为便签" };
  }
  var notes = loadNotes();
  var now = nowText();
  var idx = findNoteByName(notes, name);
  var id;
  var msg;
  if (idx >= 0) {
    id = notes[idx].id;
    notes[idx].content = text;
    notes[idx].updatedAt = now;
    msg = "便签已更新: " + name;
  } else {
    id = "note_" + Date.now().toString(36) + "_" + Math.floor(Math.random() * 100000).toString(36);
    notes.unshift({ id: id, name: name, content: text, createdAt: now, updatedAt: now });
    msg = "便签已保存: " + name;
  }
  tl.storage.set(NOTES_KEY, notes);
  return {
    ok: true,
    message: msg,
    state: { notes: noteItems(notes), selectedNote: id },
  };
});

tl.register("notes.load", function (params) {
  var st = params && params.state;
  var notes = loadNotes();
  var idx = findNoteIndex(notes, st && st.selectedNote);
  if (idx < 0) {
    return { ok: false, message: "请先选择要读取的便签" };
  }
  var rec = notes[idx];
  return {
    ok: true,
    message: "已读取便签: " + rec.name,
    state: { text: rec.content || "", result: rec.content || "", selectedNote: rec.id },
  };
});

tl.register("notes.clear", function (_params) {
  var notes = loadNotes();
  if (!notes.length) {
    return { ok: true, message: "暂无便签可清空", state: { notes: [], selectedNote: "" } };
  }
  tl.storage.set(NOTES_KEY, []);
  return {
    ok: true,
    message: "已清空全部 " + notes.length + " 条便签",
    state: { notes: [], selectedNote: "" },
  };
});

// ---------- 能力包（capabilities）方法 ----------
// 供 AI 通过 capabilities_run 调用: 与面板方法共用同一份便签数据(storage)。
// 约定: 带 preview 的能力拆成只读预览方法(不改数据)与执行方法两个插件方法。

/** 去掉便签内容首尾空白(用于判断重复内容; 空内容不参与去重)。 */
function dedupeKey(content) {
  return (content || "").replace(/^\s+|\s+$/g, "");
}

/**
 * 计算去重方案(不修改数据):
 *   keep=newest(默认, 保留最近更新的一条) | oldest(保留最早更新的一条);
 *   空内容便签不参与去重。
 */
function dedupePlan(params) {
  var keep = params && typeof params.keep === "string" ? params.keep : "newest";
  if (keep !== "oldest") keep = "newest";
  var notes = loadNotes();
  var groups = Object.create(null);
  var order = [];
  for (var i = 0; i < notes.length; i++) {
    var n = notes[i];
    var key = dedupeKey(n.content);
    if (!key) continue;
    if (!groups[key]) {
      groups[key] = [];
      order.push(key);
    }
    groups[key].push(n);
  }
  var removeIds = Object.create(null);
  var removed = [];
  var groupCount = 0;
  for (var g = 0; g < order.length; g++) {
    var list = groups[order[g]];
    if (list.length < 2) continue;
    groupCount++;
    var keepNote = list[0];
    // notes 列表新保存的在前: 更新时间相同时, 靠前的视为更新, 靠后的视为更早。
    for (var j = 1; j < list.length; j++) {
      var cand = list[j];
      if (keep === "oldest") {
        if ((cand.updatedAt || "") <= (keepNote.updatedAt || "")) keepNote = cand;
      } else if ((cand.updatedAt || "") > (keepNote.updatedAt || "")) {
        keepNote = cand;
      }
    }
    for (var x = 0; x < list.length; x++) {
      if (list[x].id === keepNote.id) continue;
      removeIds[list[x].id] = true;
      removed.push(list[x]);
    }
  }
  return { keep: keep, notes: notes, removeIds: removeIds, removed: removed, groupCount: groupCount };
}

// 能力 notes.report(read): 便签概览报告(只读)。
tl.register("cap.report", function (_params) {
  var notes = loadNotes();
  if (!notes.length) {
    return { ok: true, message: "便签概览：当前没有便签。" };
  }
  var totalChars = 0;
  var emptyCount = 0;
  var groups = Object.create(null);
  var latest = "";
  for (var i = 0; i < notes.length; i++) {
    var n = notes[i];
    var content = n.content || "";
    totalChars += charsOf(content).length;
    if (!dedupeKey(content)) emptyCount++;
    var key = dedupeKey(content);
    if (key) groups[key] = (groups[key] || 0) + 1;
    if ((n.updatedAt || "") > latest) latest = n.updatedAt || "";
  }
  var dupGroups = 0;
  var dupExtra = 0;
  for (var k in groups) {
    if (groups[k] > 1) {
      dupGroups++;
      dupExtra += groups[k] - 1;
    }
  }
  return {
    ok: true,
    message: [
      "便签概览：",
      "- 便签总数：" + notes.length,
      "- 总字符数：" + totalChars,
      "- 空内容便签：" + emptyCount,
      "- 重复内容组数：" + dupGroups + "（可删除重复项 " + dupExtra + " 条）",
      "- 最近更新时间：" + (latest || "未知"),
    ].join("\n"),
  };
});

// 能力 notes.dedupe 的预览方法(只读): 列出将删除的重复便签, 不修改数据。
tl.register("cap.dedupe.preview", function (params) {
  var plan = dedupePlan(params);
  if (!plan.removed.length) {
    return {
      ok: true,
      message: "预览：当前共 " + plan.notes.length + " 条便签，没有发现可去重的重复内容。",
    };
  }
  var lines = [
    "预览：当前共 " + plan.notes.length + " 条便签，发现 " + plan.groupCount +
      " 组重复内容，将删除 " + plan.removed.length + " 条重复便签（保留" +
      (plan.keep === "oldest" ? "最早更新" : "最近更新") + "的一条）。",
  ];
  for (var i = 0; i < plan.removed.length; i++) {
    lines.push("- 将删除：「" + plan.removed[i].name + "」（" + charsOf(plan.removed[i].content || "").length + " 字）");
  }
  lines.push("本次为预览，未修改任何便签；确认后以 preview=false 执行。");
  return { ok: true, message: lines.join("\n") };
});

// 能力 notes.dedupe 的执行方法(write): 按内容去重, 内容相同的便签只保留一条。
tl.register("cap.dedupe", function (params) {
  var plan = dedupePlan(params);
  if (!plan.removed.length) {
    return {
      ok: true,
      message: "当前没有需要去重的便签",
      state: { notes: noteItems(plan.notes), selectedNote: resolveSelected(plan.notes, "") },
    };
  }
  var kept = [];
  for (var i = 0; i < plan.notes.length; i++) {
    if (!plan.removeIds[plan.notes[i].id]) kept.push(plan.notes[i]);
  }
  tl.storage.set(NOTES_KEY, kept);
  return {
    ok: true,
    message: "已删除 " + plan.removed.length + " 条重复便签，剩余 " + kept.length + " 条",
    state: { notes: noteItems(kept), selectedNote: resolveSelected(kept, "") },
  };
});

// 能力 notes.wipe 的预览方法(只读): 统计将清空的便签数量, 不修改数据。
tl.register("cap.wipe.preview", function (_params) {
  var notes = loadNotes();
  if (!notes.length) {
    return { ok: true, message: "预览：当前没有便签，无需清空。" };
  }
  var chars = 0;
  for (var i = 0; i < notes.length; i++) chars += charsOf(notes[i].content || "").length;
  return {
    ok: true,
    message: "预览：当前共 " + notes.length + " 条便签（合计 " + chars +
      " 字），执行清空后将被全部删除且不可恢复。本次为预览，未修改任何便签。",
  };
});

tl.register("notes.delete", function (params) {
  var st = params && params.state;
  var notes = loadNotes();
  var idx = findNoteIndex(notes, st && st.selectedNote);
  if (idx < 0) {
    return { ok: false, message: "请先选择要删除的便签" };
  }
  var removed = notes.splice(idx, 1)[0];
  tl.storage.set(NOTES_KEY, notes);
  return {
    ok: true,
    message: "已删除便签: " + removed.name,
    state: { notes: noteItems(notes), selectedNote: resolveSelected(notes, "") },
  };
});

console.log("js-demo 后端已加载, 插件=" + tl.plugin.id + " 运行时=" + tl.plugin.runtime);
