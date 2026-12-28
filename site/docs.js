(() => {
  const links = [...document.querySelectorAll('.doc-link')];
  const sections = [...document.querySelectorAll('.doc-section')];
  const sidebar = document.querySelector('.docs-sidebar');
  const toggle = document.querySelector('.docs-toggle');
  const search = document.getElementById('doc-search');
  const empty = document.getElementById('docs-empty');

  function setActive(slug) {
    links.forEach((a) => a.classList.toggle('active', a.dataset.target === slug));
  }
  function closeSidebar() { sidebar && sidebar.classList.remove('open'); }
  if (toggle && sidebar) toggle.addEventListener('click', () => sidebar.classList.toggle('open'));
  document.addEventListener('click', (e) => {
    if (window.innerWidth <= 960 && sidebar && sidebar.classList.contains('open') && !sidebar.contains(e.target) && e.target !== toggle) closeSidebar();
  });

  function hashTarget() {
    const id = decodeURIComponent(location.hash.slice(1));
    if (!id) return;
    const el = document.getElementById(id);
    if (el) { setActive(el.id); if (el.classList.contains('doc-section')) el.scrollIntoView({ block: 'start' }); closeSidebar(); }
  }
  window.addEventListener('hashchange', hashTarget);
  links.forEach((a) => a.addEventListener('click', () => { setActive(a.dataset.target); if (search && search.value) { search.value = ''; filter(''); } closeSidebar(); }));
  if (location.hash) setTimeout(hashTarget, 80);
  else if (links[0]) setActive(links[0].dataset.target);

  let raf = null;
  function spy() {
    raf = null;
    const top = window.scrollY + 140;
    let active = sections[0];
    for (const sec of sections) { if (sec.offsetTop <= top) active = sec; }
    if (active) setActive(active.id);
  }
  window.addEventListener('scroll', () => { if (!raf) raf = requestAnimationFrame(spy); }, { passive: true });

  function filter(q) {
    const needle = q.trim().toLowerCase();
    let any = false;
    sections.forEach((sec, i) => {
      const matched = !needle || sec.textContent.toLowerCase().includes(needle);
      sec.hidden = !matched;
      if (links[i]) links[i].hidden = !matched;
      if (matched) any = true;
    });
    if (empty) empty.hidden = any;
  }
  if (search) search.addEventListener('input', () => filter(search.value));
})();
