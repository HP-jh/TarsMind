(function () {
  try {
    var t = localStorage.getItem('tm-theme');
    document.documentElement.dataset.theme = t === 'dark' ? 'dark' : 'light';
  } catch (e) {
    document.documentElement.dataset.theme = 'light';
  }
  document.addEventListener('DOMContentLoaded', function () {
    if (document.body) document.body.dataset.theme = document.documentElement.dataset.theme;
  });
})();
