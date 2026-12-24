const byID = id => document.getElementById(id);
const grid = byID('grid');
const search = byID('search');
const cards = new Map(Array.from(grid.children, node => [node.dataset.name, node]));
const links = () => Array.from(grid.querySelectorAll('a:not([hidden])'));
function filter() {
  const query = search.value.trim().toLowerCase();
  for (const node of cards.values()) node.hidden = !node.dataset.search.toLowerCase().includes(query);
  byID('no-match').hidden = !cards.size || Array.from(cards.values()).some(node => !node.hidden);
}
function syncFilter() {
  byID('filter').hidden = cards.size <= 6;
  if (cards.size <= 6) search.value = '';
  byID('empty').hidden = cards.size > 0;
  filter();
}
function element(tag, className, text) {
  const node = document.createElement(tag);
  node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
}
function update(d) {
  const names = new Set(d.Routes.map(app => app.Name));
  for (const [name, node] of cards) {
    if (!names.has(name)) {
      if (node === document.activeElement) node.addEventListener('blur', () => {
        if (node.dataset.removed) { node.remove(); cards.delete(name); syncFilter(); }
      }, {once:true});
      else { node.remove(); cards.delete(name); }
      node.dataset.removed = 'true';
    }
  }
  for (const app of d.Routes) {
    let node = cards.get(app.Name);
    if (!node) {
      node = element(app.Reserved ? 'article' : 'a', 'card new');
      node.dataset.name = app.Name;
      if (!app.Reserved) node.href = '/' + encodeURIComponent(app.Name) + '/';
      cards.set(app.Name, node);
      grid.append(node);
    }
    delete node.dataset.removed;
    node.dataset.search = [app.Label, app.Name, app.Description].join(' ');
    const icon = element('span', 'icon', app.Icon);
    icon.dataset.tone = app.Hue;
    icon.setAttribute('aria-hidden', 'true');
    const text = element('span', 'card-text');
    text.append(element('strong', '', app.Label), element('span', 'description', app.Description),
      element('small', '', ':' + app.Port + (app.Age ? ' · ' + app.Age : '')));
    const status = element('span', 'status');
    const dot = element('span', app.Reachable && !app.Reserved ? 'dot ok' : 'dot');
    dot.setAttribute('aria-hidden', 'true');
    status.append(dot, element('span', '', app.State), element('small', '', app.Alias ? 'alias' : 'process'));
    const rendered = [app.Icon,app.Hue,app.Label,app.Description,app.Port,app.Age,app.State,app.Alias].join('\0');
    if (node.dataset.rendered !== rendered) { node.replaceChildren(icon, text, status); node.dataset.rendered = rendered; }
  }
  byID('running').textContent = d.Running + ' running';
  byID('updated').dateTime = d.Updated;
  byID('updated').textContent = new Date(d.Updated).toLocaleTimeString();
  byID('error').hidden = !d.Error;
  byID('error').textContent = d.Error;
  grid.classList.toggle('stale', Boolean(d.Error));
  syncFilter();
}
search.addEventListener('input', filter);
search.addEventListener('keydown', e => {
  if (e.key === 'Enter') links()[0]?.click();
});
document.addEventListener('keydown', e => {
  if (e.altKey || e.ctrlKey || e.metaKey || document.activeElement.matches('input,textarea,button,[contenteditable]')) return;
  if (e.key === '/' && !byID('filter').hidden) { e.preventDefault(); search.focus(); return; }
  const direction = ['ArrowDown','j'].includes(e.key) ? 1 : ['ArrowUp','k'].includes(e.key) ? -1 : 0;
  if (!direction) return;
  const visible = links();
  const index = visible.indexOf(document.activeElement);
  const next = index < 0 ? (direction > 0 ? 0 : visible.length - 1) : index + direction;
  if (visible[next]) { e.preventDefault(); visible[next].focus(); }
});
for (const button of document.querySelectorAll('[data-copy]')) {
  button.hidden = !navigator.clipboard;
  button.addEventListener('click', async () => {
    try {
      await navigator.clipboard.writeText(byID(button.dataset.copy).textContent);
      byID('copied').textContent = 'Copied';
    } catch { byID('copied').textContent = 'Clipboard unavailable'; }
  });
}
syncFilter();
const events = new EventSource('/_gw/events');
events.onmessage = event => update(JSON.parse(event.data));
