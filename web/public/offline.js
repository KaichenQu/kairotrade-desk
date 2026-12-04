const status = document.getElementById('status');
const retry = document.getElementById('retry');

try {
  if (localStorage.getItem('ab-lang') === 'zh') {
    document.documentElement.lang = 'zh-CN';
    status.textContent = '暂时离线';
    retry.textContent = '重新连接';
  }
} catch {
  // The English page also works when storage is unavailable.
}

retry.addEventListener('click', () => location.reload());
