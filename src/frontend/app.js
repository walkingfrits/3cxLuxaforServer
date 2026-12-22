let token = sessionStorage.getItem('token') || '';
const $ = (id) => document.getElementById(id);

async function call(method, path, body) {
  const res = await fetch(path, {
    method,
    headers: { 'Authorization': 'Bearer ' + token, 'Content-Type': 'application/json' },
    body: body ? JSON.stringify(body) : undefined,
  });
  if (res.status === 401) { logout(); throw new Error('unauthorized'); }
  if (!res.ok) { alert('Fout: ' + (await res.text())); throw new Error(res.status); }
  return res.status === 204 ? null : res.json();
}

function logout() {
  sessionStorage.removeItem('token');
  token = '';
  $('app').classList.add('hidden');
}

function cell(tr, text) {
  const td = document.createElement('td');
  td.textContent = text;
  tr.appendChild(td);
  return td;
}

function button(label, cls, fn) {
  const b = document.createElement('button');
  b.textContent = label;
  if (cls) b.className = cls;
  b.addEventListener('click', fn);
  return b;
}

async function load() {
  const users = await call('GET', '/api/users');
  $('app').classList.remove('hidden');
  $('users').replaceChildren(...users.map((u) => {
    const tr = document.createElement('tr');
    cell(tr, u.name); cell(tr, u.extension); cell(tr, u.lamp_url); cell(tr, u.status);
    const td = document.createElement('td');
    td.append(
      button('Wijzig', 'secondary', () => {
        $('u-id').value = u.id; $('u-name').value = u.name; $('u-ext').value = u.extension;
        $('u-url').value = u.lamp_url; $('u-key').value = '';
      }),
      ' ',
      button('Verwijder', 'danger', async () => {
        if (confirm('Gebruiker verwijderen?')) { await call('DELETE', '/api/users/' + u.id); load(); }
      }),
    );
    tr.appendChild(td);
    return tr;
  }));
  const keys = await call('GET', '/api/keys');
  $('keys').replaceChildren(...keys.map((k) => {
    const tr = document.createElement('tr');
    cell(tr, k.label);
    const td = document.createElement('td');
    td.appendChild(button('Verwijder', 'danger', async () => {
      if (confirm('Key verwijderen?')) { await call('DELETE', '/api/keys/' + k.id); load(); }
    }));
    tr.appendChild(td);
    return tr;
  }));
}

function resetUserForm() { $('user-form').reset(); $('u-id').value = ''; }

$('login').addEventListener('submit', (e) => {
  e.preventDefault();
  token = $('token').value;
  sessionStorage.setItem('token', token);
  load().catch(() => {});
});

$('user-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const body = { name: $('u-name').value, extension: $('u-ext').value, lamp_url: $('u-url').value, lamp_key: $('u-key').value };
  const id = $('u-id').value;
  await call(id ? 'PUT' : 'POST', id ? '/api/users/' + id : '/api/users', body);
  resetUserForm();
  load();
});
$('u-cancel').addEventListener('click', resetUserForm);

$('key-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const k = await call('POST', '/api/keys', { label: $('k-label').value });
  $('new-key').textContent = 'Nieuwe key (wordt maar één keer getoond): ' + k.key;
  $('new-key').classList.remove('hidden');
  $('key-form').reset();
  load();
});

if (token) load().catch(() => {});
