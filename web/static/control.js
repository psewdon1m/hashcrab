(() => {
  const root = document.documentElement;
  const keys = {dark:"--dark",light:"--light",accent:"--accent"};
  for (const [key, css] of Object.entries(keys)) {
    const saved = localStorage.getItem("hashcrab-theme-"+key);
    if (saved) root.style.setProperty(css, saved);
  }
  const bindTheme = () => {
    for (const [key, css] of Object.entries(keys)) {
      const input = document.getElementById("theme-"+key);
      if (!input) continue;
      const value = getComputedStyle(root).getPropertyValue(css).trim();
      if (/^#[0-9a-f]{6}$/i.test(value)) input.value = value;
      input.addEventListener("input", () => {
        root.style.setProperty(css, input.value);
        localStorage.setItem("hashcrab-theme-"+key, input.value);
      });
    }
    document.getElementById("theme-reset")?.addEventListener("click", () => {
      for (const key of Object.keys(keys)) localStorage.removeItem("hashcrab-theme-"+key);
      location.reload();
    });
  };
  const bindFilter = () => {
    const input = document.querySelector("[data-table-filter]");
    const rows = [...document.querySelectorAll("tbody tr")];
    if (!input) return;
    input.addEventListener("input", () => {
      const query = input.value.toLowerCase();
      let visible = 0;
      for (const row of rows) {
        const match = row.textContent.toLowerCase().includes(query);
        row.hidden = !match;
        if (match) visible++;
      }
      const count = document.querySelector("[data-result-count]");
      if (count) count.textContent = String(visible);
    });
  };
  const bindPage = () => {
    bindTheme();
    bindFilter();
  };
  const sidebar = document.getElementById("sidebar");
  const menu = document.querySelector(".menu-toggle");
  const narrow = matchMedia("(max-width: 720px)");
  function setMenu(open) {
    if (!sidebar || !menu) return;
    sidebar.classList.toggle("open", open);
    sidebar.inert = narrow.matches && !open;
    menu.setAttribute("aria-expanded", String(open));
  }
  setMenu(false);
  narrow.addEventListener("change", () => setMenu(false));
  menu?.addEventListener("click", () => {
    const open = menu.getAttribute("aria-expanded") !== "true";
    setMenu(open);
    if (open) sidebar.querySelector("nav a")?.focus();
  });
  document.addEventListener("keydown", event => {
    if (event.key === "Escape" && menu?.getAttribute("aria-expanded") === "true") {
      setMenu(false);
      menu.focus();
    }
  });
  bindPage();
})();

(() => {
  const button = document.querySelector('[data-refresh]');
  const auto = document.querySelector('[data-auto-refresh]');
  const status = document.querySelector('[data-refresh-status]');
  if (!button || !auto || !status) return;
  let refreshing = false;
  const pref = 'hashcrab-auto-refresh';
  auto.checked = localStorage.getItem(pref) !== 'off';
  auto.addEventListener('change', () => localStorage.setItem(pref, auto.checked ? 'on' : 'off'));
  async function refresh(manual) {
    const current = document.querySelector('[data-observation-results]');
    if (refreshing || document.hidden || (!manual && current.contains(document.activeElement))) return;
    refreshing = true;
    status.textContent = 'Refreshing…';
    try {
      const response = await fetch(location.href, {credentials: 'same-origin', cache: 'no-store', signal: AbortSignal.timeout(8000)});
      if (response.redirected && new URL(response.url).pathname === '/login') {
        status.textContent = 'Session expired. Sign in again to refresh. Last successful data is shown.';
        auto.checked = false;
        return;
      }
      if (!response.ok) throw new Error('Refresh failed');
      const page = new DOMParser().parseFromString(await response.text(), 'text/html');
      const incoming = page.querySelector('[data-observation-results]');
      if (!incoming) throw new Error('Incomplete response');
      const focus = document.activeElement;
      const href = current.contains(focus) && focus.tagName === 'A' ? focus.getAttribute('href') : '';
      const scroll = Array.from(current.querySelectorAll('.table-wrap'), element => element.scrollLeft);
      current.replaceChildren(...incoming.childNodes);
      current.querySelectorAll('.table-wrap').forEach((element, index) => { element.scrollLeft = scroll[index] || 0; });
      if (href) Array.from(current.querySelectorAll('a')).find(anchor => anchor.getAttribute('href') === href)?.focus();
      status.textContent = 'Updated';
    } catch {
      status.textContent = 'Stale · Refresh failed. Last successful data is shown.';
    } finally {
      refreshing = false;
    }
  }
  button.addEventListener('click', () => refresh(true));
  setInterval(() => { if (auto.checked) refresh(false); }, 30000);
})();
