// 站点脚本: 主题切换与年份展示, 不依赖任何外部库。
(function () {
  'use strict';

  var root = document.documentElement;
  var toggle = document.getElementById('themeToggle');
  var saved = null;

  try {
    saved = localStorage.getItem('termlink-site-theme');
  } catch (e) {
    saved = null;
  }

  // 默认深色; 用户手动切换后记住选择。
  if (saved === 'light' || saved === 'dark') {
    root.setAttribute('data-theme', saved);
  }

  if (toggle) {
    toggle.addEventListener('click', function () {
      var next = root.getAttribute('data-theme') === 'dark' ? 'light' : 'dark';
      root.setAttribute('data-theme', next);
      try {
        localStorage.setItem('termlink-site-theme', next);
      } catch (e) {
        // 隐私模式下 localStorage 不可用时忽略, 不影响本次切换。
      }
    });
  }
})();
