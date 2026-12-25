const CACHE_NAME = 'filebridge-shell-v58-rdperf5';
const SHELL = ['/', '/index.html', '/style.css?v=20261224-choose2', '/desk.css?v=20261224-flow', '/intel.css?v=20261224-viewertools4', '/i18n.js?v=20261224-canvas1', '/app.js?v=20261224-repo6', '/rd.css?v=20261224-rdssh2', '/rd.js?v=20261225-rdperf5', '/ai-format.js', '/ai-format.css', '/canvas.css?v=20261224-canvas6', '/canvas.js?v=20261224-canvas7', '/zen.css?v=20261224-zen1', '/repo.css?v=20261224-repo2', '/manifest.webmanifest', '/icon.svg?v=20261224-xiaoke14', '/hero.css?v=20261224-skins1', '/hero.js?v=20261224-skins1'];

self.addEventListener('install', function (event) {
  event.waitUntil(
    caches.open(CACHE_NAME).then(function (cache) { return cache.addAll(SHELL); }).then(function () {
      return self.skipWaiting();
    })
  );
});

self.addEventListener('activate', function (event) {
  event.waitUntil(
    caches.keys().then(function (keys) {
      return Promise.all(keys.filter(function (k) { return k !== CACHE_NAME; }).map(function (k) { return caches.delete(k); }));
    }).then(function () { return self.clients.claim(); })
  );
});

self.addEventListener('fetch', function (event) {
  const req = event.request;
  if (req.method !== 'GET') return;
  const url = new URL(req.url);
  if (url.origin !== self.location.origin) return;
  if (url.pathname.indexOf('/api/') === 0) return; // API 始终走网络

  // 页面导航：网络优先，失败回退缓存首页
  if (req.mode === 'navigate') {
    event.respondWith(
      fetch(req).then(function (resp) {
        const copy = resp.clone();
        caches.open(CACHE_NAME).then(function (cache) { cache.put('/', copy); });
        return resp;
      }).catch(function () { return caches.match('/'); })
    );
    return;
  }
  // 带版本号的静态资源：缓存优先（版本串变化即换缓存键，不会命中旧文件）
  if (url.searchParams.has('v')) {
    event.respondWith(
      caches.match(req).then(function (cached) {
        if (cached) return cached;
        return fetch(req).then(function (resp) {
          if (resp && resp.status === 200) {
            const copy = resp.clone();
            caches.open(CACHE_NAME).then(function (cache) { cache.put(req, copy); });
          }
          return resp;
        });
      })
    );
    return;
  }
  // 静态资源：网络优先（保证更新后立即生效），失败时回退缓存
  event.respondWith(
    fetch(req).then(function (resp) {
      if (resp && resp.status === 200) {
        const copy = resp.clone();
        caches.open(CACHE_NAME).then(function (cache) { cache.put(req, copy); });
      }
      return resp;
    }).catch(function () {
      return caches.match(req).then(function (cached) {
        if (cached) return cached;
        if (url.pathname === '/app.js' || url.pathname === '/style.css') {
          return caches.match(url.pathname.indexOf('app.js') !== -1 ? '/app.js?v=20261224-repo6' : '/style.css?v=20261224-choose2');
        }
        return cached;
      });
    })
  );
});
