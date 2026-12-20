// 站点脚本: 主题切换、截图分类筛选与大图预览, 不依赖任何外部库。
(function () {
  'use strict';

  var root = document.documentElement;

  // ---------- 主题切换: 记住用户选择, 默认深色 ----------
  var toggle = document.getElementById('themeToggle');
  try {
    var savedTheme = localStorage.getItem('termlink-site-theme');
    if (savedTheme === 'light' || savedTheme === 'dark') {
      root.setAttribute('data-theme', savedTheme);
    }
  } catch (e) {
    // 隐私模式下 localStorage 不可用时忽略, 保持默认主题。
  }

  if (toggle) {
    toggle.addEventListener('click', function () {
      var next = root.getAttribute('data-theme') === 'dark' ? 'light' : 'dark';
      root.setAttribute('data-theme', next);
      try {
        localStorage.setItem('termlink-site-theme', next);
      } catch (e) {
        // 同上, 仅当前页面生效。
      }
    });
  }

  // ---------- 截图分类筛选 ----------
  var galleryItems = Array.prototype.slice.call(document.querySelectorAll('.gallery-item'));
  var filterBtns = Array.prototype.slice.call(document.querySelectorAll('.filter-btn'));

  filterBtns.forEach(function (btn) {
    btn.addEventListener('click', function () {
      var filter = btn.getAttribute('data-filter');
      filterBtns.forEach(function (item) {
        item.classList.toggle('is-active', item === btn);
      });
      galleryItems.forEach(function (item) {
        var matched = filter === 'all' || item.getAttribute('data-category') === filter;
        item.classList.toggle('is-hidden', !matched);
      });
    });
  });

  // ---------- 大图预览 ----------
  var lightbox = document.getElementById('lightbox');
  var lightboxImg = document.getElementById('lightboxImg');
  var lightboxCap = document.getElementById('lightboxCap');
  var prevBtn = document.getElementById('lightboxPrev');
  var nextBtn = document.getElementById('lightboxNext');
  if (!lightbox || !lightboxImg || !lightboxCap) return;

  // 浏览列表以全部截图为准: 点击顶部大图或功能卡片里的截图, 也能接着看下一张。
  var shots = galleryItems.map(function (item) {
    var img = item.querySelector('img');
    return {
      src: item.getAttribute('data-src') || '',
      cap: item.getAttribute('data-cap') || '',
      alt: img ? img.alt : '',
      item: item
    };
  });

  var currentIndex = 0;
  var lastFocus = null;

  /** 按当前索引刷新预览图、说明与前后按钮状态。 */
  function renderShot() {
    var shot = shots[currentIndex];
    if (!shot) return;
    lightboxImg.src = shot.src;
    lightboxImg.alt = shot.alt;
    lightboxCap.textContent = shot.cap;
    var multiple = shots.length > 1;
    prevBtn.hidden = !multiple;
    nextBtn.hidden = !multiple;
    if (multiple) {
      prevBtn.disabled = currentIndex === 0;
      nextBtn.disabled = currentIndex === shots.length - 1;
    }
  }

  /** 打开预览: 找到触发元素对应的截图索引。 */
  function openLightbox(trigger) {
    var src = trigger.getAttribute('data-src');
    var index = -1;
    if (trigger.classList && trigger.classList.contains('gallery-item')) {
      index = shots.findIndex(function (shot) { return shot.item === trigger; });
    }
    if (index < 0) {
      index = shots.findIndex(function (shot) { return shot.src === src; });
    }
    if (index < 0) {
      // 触发截图的路径未落在图库内时, 只展示这一张。
      var img = trigger.querySelector('img');
      shots.push({
        src: src,
        cap: trigger.getAttribute('data-cap') || '',
        alt: img ? img.alt : '',
        item: trigger
      });
      index = shots.length - 1;
    }
    currentIndex = index;
    lastFocus = document.activeElement;
    renderShot();
    lightbox.hidden = false;
    document.body.style.overflow = 'hidden';
    var closeBtn = lightbox.querySelector('.lightbox-close');
    if (closeBtn) closeBtn.focus();
  }

  /** 关闭预览并恢复页面滚动与焦点。 */
  function closeLightbox() {
    if (lightbox.hidden) return;
    lightbox.hidden = true;
    lightboxImg.src = '';
    document.body.style.overflow = '';
    if (lastFocus && typeof lastFocus.focus === 'function') lastFocus.focus();
  }

  /** 切换到上/下一张, 到头时循环。 */
  function stepLightbox(delta) {
    if (shots.length <= 1) return;
    currentIndex = (currentIndex + delta + shots.length) % shots.length;
    renderShot();
  }

  // 页面内所有带 data-src 的截图都可点开放大。
  document.addEventListener('click', function (event) {
    var closeTrigger = event.target.closest('[data-lightbox-close]');
    if (closeTrigger) {
      closeLightbox();
      return;
    }
    var trigger = event.target.closest('[data-src]');
    if (trigger && !lightbox.contains(trigger)) {
      event.preventDefault();
      openLightbox(trigger);
    }
  });

  prevBtn.addEventListener('click', function () { stepLightbox(-1); });
  nextBtn.addEventListener('click', function () { stepLightbox(1); });

  document.addEventListener('keydown', function (event) {
    if (lightbox.hidden) return;
    if (event.key === 'Escape') {
      closeLightbox();
    } else if (event.key === 'ArrowLeft') {
      stepLightbox(-1);
    } else if (event.key === 'ArrowRight') {
      stepLightbox(1);
    }
  });
})();
