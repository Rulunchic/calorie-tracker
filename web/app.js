import { normalize, suggestions } from './foods.js'
import { createPlanModal } from './plan.js'
import { scanPhoto, scanVideo } from './scanner.js'

const $ = (selector) => document.querySelector(selector)
const dialog = $('dialog')
const content = $('#content')
const meals = {
  breakfast: ['Завтрак', 'pancakes'],
  lunch: ['Обед', 'burger'],
  dinner: ['Ужин', 'sushi'],
  snack: ['Перекус', 'apple'],
}
const nutrients = {
  calories: ['Калории', 'ккал'],
  protein: ['Белки', 'г', '#629bc5'],
  fat: ['Жиры', 'г', '#dfa74f'],
  carbs: ['Углеводы', 'г', '#9981c7'],
}
const defaults = { calories: 2000, protein: 125, fat: 67, carbs: 225 }
const icon = (name) => '<svg aria-hidden="true"><use href="/icons.svg#' + name + '"/></svg>'
const escapeHTML = (value) =>
  String(value).replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;').replaceAll('"', '&quot;')
const number = (n, digits = 1) =>
  n.toLocaleString('ru-RU', { maximumFractionDigits: digits }).replace(/(\d)(?=\d{3}(?:,|$))/g, '$1 ')
const localDate = (date) =>
  [date.getFullYear(), String(date.getMonth() + 1).padStart(2, '0'), String(date.getDate()).padStart(2, '0')].join(
    '-',
  )
const today = () => localDate(new Date())
const asDate = (key) => new Date(key + 'T12:00:00')
const humanDate = (key) =>
  asDate(key).toLocaleDateString('ru-RU', {
    day: 'numeric',
    month: 'long',
    year: key.slice(0, 4) === today().slice(0, 4) ? undefined : 'numeric',
  })
const shortValues = (n) => 'Б ' + number(n.protein) + ' · Ж ' + number(n.fat) + ' · У ' + number(n.carbs) + ' г'
const percent = (n, goal) => Math.min((n / goal) * 100, 100) + '%'
let settings
let lastToday = today()
let date = lastToday
let day
let requestID = 0
let noticeTimer

async function api(url, method = 'GET', data) {
  if (window.__TAURI__) {
    const json = await window.__TAURI__.core.invoke('request', {
      method, path: url, body: JSON.stringify(data ?? null),
    }).catch(() => { throw Error('Не удалось выполнить операцию на устройстве.') })
    const result = JSON.parse(json)
    if (result?.error) throw Error(result.error)
    return result
  }
  const response = await fetch('/api/' + url, {
    method,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(data),
  }).catch(() => {
    throw Error('Нет связи с сервером. Проверьте подключение.')
  })
  const result = await response.json()
  if (!response.ok) throw Error(result.error || 'Ошибка сервера')
  return result
}

function showError(error) {
  const output = $(dialog.open ? '#form-error' : '#error')
  output.hidden = false
  output.textContent = error.message
  output.scrollIntoView({ block: 'nearest' })
}

function notice(message) {
  clearTimeout(noticeTimer)
  $('#notice').textContent = message
  $('#notice').hidden = false
  noticeTimer = setTimeout(() => ($('#notice').hidden = true), 2800)
}

function open(title, html) {
  $('#modal-title').textContent = title
  content.innerHTML = html
  $('#form-error').hidden = true
  if (!dialog.open) dialog.showModal()
  dialog.scrollTop = 0
}

function onSubmit(action) {
  const form = $('dialog form')
  form.onsubmit = async (event) => {
    event.preventDefault()
    const button = form.querySelector('[type=submit]')
    if (button.disabled) return
    $('#form-error').hidden = true
    button.disabled = true
    try {
      await action(form)
    } catch (error) {
      if (form.isConnected) showError(error)
    } finally {
      button.disabled = false
    }
  }
}

function render() {
  const goals = settings?.goals ?? defaults
  const { total, items } = day
  $('#date').value = date
  $('#current').textContent = (date === today() ? 'Сегодня, ' : '') + humanDate(date)
  $('#energy').innerHTML =
    '<strong>' + number(total.calories, 0) + '</strong><span>/ ' + number(goals.calories) + ' ккал</span>'
  $('#progress').style.width = percent(total.calories, goals.calories)
  const left = Math.round(goals.calories - total.calories)
  $('#remaining').innerHTML =
    (left < 0 ? 'Сверх цели ' : 'Осталось ') + '<b>' + number(Math.abs(left)) + ' ккал</b>'
  $('#macros').innerHTML = Object.entries(nutrients)
    .slice(1)
    .map(
      ([key, [label, unit, color]]) =>
        `<div style="--tone:${color}">
      <div class="macro-name">${label}</div>
      <div class="numbers"><strong>${number(total[key])}</strong><span>/ ${number(goals[key])} ${unit}</span></div>
      <div class="track"><div style="width:${percent(total[key], goals[key])}"></div></div>
    </div>`,
    )
    .join('')
  $('#meals').innerHTML = Object.entries(meals)
    .map(([key, [name, image]]) => {
      const entries = items.filter((item) => item.meal === key)
      const kcal = entries.reduce((sum, item) => sum + item.total.calories, 0)
      return `<section class="meal">
      <div class="meal-head">
        <img src="/${image}.webp" alt="">
        <div><h3>${name}</h3><p>${number(kcal, 0)} ккал</p></div>
        <button data-add="${key}" class="round" aria-label="Добавить блюдо · ${name}">${icon('Plus')}</button>
      </div>
      ${entries
        .map(
          (item) => `<button class="entry" data-id="${item.id}">
        <span>${escapeHTML(item.name)}<small>${number(item.grams)} г · ${number(item.total.calories, 0)} ккал · ${shortValues(item.total)}</small></span>${icon('Pencil')}
      </button>`,
        )
        .join('')}
    </section>`
    })
    .join('')
}

async function loadDay(key) {
  const version = ++requestID
  $('#error').hidden = true
  try {
    const result = await api('diary?date=' + key)
    if (version !== requestID) return
    date = key
    day = result
    render()
  } catch (error) {
    if (version === requestID) {
      $('#date').value = date
      showError(error)
    }
  }
}

function moveDay(step) {
  const next = asDate(date)
  next.setDate(next.getDate() + step)
  if (next.getFullYear() >= 1900 && next.getFullYear() <= 9999) loadDay(localDate(next))
}

function history(month = date.slice(0, 7)) {
  const start = asDate(month + '-01')
  open(
    'История',
    `<div class="stack">
    <div class="month">
      <button id="older" aria-label="Предыдущий месяц">${icon('ChevronLeft')}</button>
      ${start.toLocaleDateString('ru-RU', { month: 'long', year: 'numeric' })}
      <button id="newer" aria-label="Следующий месяц">${icon('ChevronRight')}</button>
    </div>
    <div id="days" class="hint">Загрузка…</div>
    <button class="outline" id="today">К сегодняшнему дню</button>
  </div>`,
  )
  const list = $('#days')
  function move(step) {
    start.setMonth(start.getMonth() + step)
    if (start.getFullYear() >= 1900 && start.getFullYear() <= 9999) history(localDate(start).slice(0, 7))
  }
  $('#older').onclick = () => move(-1)
  $('#newer').onclick = () => move(1)
  $('#today').onclick = () => {
    dialog.close()
    loadDay(today())
  }
  api('history?month=' + month)
    .then((days) => {
      list.className = ''
      list.innerHTML =
        days
          .map(
            (d) => `<button class="choice" data-day="${d.date}">
      <span>${humanDate(d.date)}<small>${shortValues(d)}</small></span>${number(d.calories, 0)} ккал
    </button>`,
          )
          .join('') || '<p class="hint">За этот месяц записей нет.</p>'
      list.onclick = (event) => {
        const row = event.target.closest('button')
        if (row) {
          dialog.close()
          loadDay(row.dataset.day)
        }
      }
    })
    .catch((error) => {
      if (list.isConnected) showError(error)
    })
}

function decimal(name, label, value = '', max = 1000, min = 0) {
  return `<label>${label}<input required name="${name}" type="text" inputmode="decimal"
    value="${value}" pattern="[0-9]+([.,][0-9]+)?" title="Введите число" data-min="${min}" data-max="${max}"></label>`
}

function readNumber(form, name, validate = true) {
  const input = form.elements[name]
  const n = Number(input.value.replace(',', '.'))
  const { min, max } = input.dataset
  if (validate && (!Number.isFinite(n) || n < Number(min) || n > Number(max))) {
    input.focus()
    throw Error(input.parentElement.textContent.trim() + ' — допустимо от ' + min + ' до ' + max)
  }
  return n
}

function select(name, label, options, selected) {
  return `<label>${label}<select name="${name}">${Object.entries(options)
    .map(([key, value]) => `<option value="${key}" ${key === selected ? 'selected' : ''}>${value}</option>`)
    .join('')}</select></label>`
}

function nutritionInputs(values = {}, goals = false) {
  return (
    '<div class="fields">' +
    Object.entries(nutrients)
      .map(([key, [name, unit]]) =>
        decimal(
          key,
          name + ', ' + unit,
          values[key],
          goals ? (key === 'calories' ? 15000 : 2000) : key === 'calories' ? 1000 : 100,
          goals ? 1 : 0,
        ),
      )
      .join('') +
    '</div>'
  )
}

function readValues(form, validate = true) {
  return Object.fromEntries(Object.keys(nutrients).map((key) => [key, readNumber(form, key, validate)]))
}

function search(meal, query = '') {
  open(
    'Добавить блюдо',
    `<div class="stack">
    <form class="row search">
      <input type="search" required maxlength="100" name="query" placeholder="Найти продукт или блюдо" aria-label="Поиск по каталогу" autocomplete="off" value="${escapeHTML(query)}">
      <button type="submit" class="primary" aria-label="Найти">${icon('Search')}</button>
    </form>
    <div class="fields search-actions">
      <button class="outline" id="scan">${icon('ScanLine')}Сканировать</button>
      <button class="outline" id="manual">${icon('Pencil')}Вручную</button>
    </div>
    <div id="matches" aria-live="polite"></div>
    <p class="hint">КБЖУ на 100 г · Средние значения и данные <a href="https://world.openfoodfacts.org/" target="_blank" rel="noopener">Open Food Facts</a> (<a href="https://opendatacommons.org/licenses/odbl/1-0/" target="_blank" rel="noopener">ODbL</a>)</p>
  </div>`,
  )
  const input = $('input[name=query]')
  const list = $('#matches')
  const manual = () => editFood(meal, { name: input.value.trim() })
  $('#manual').onclick = manual
  $('#scan').onclick = () => scanner(meal, input.value)
  let timer
  let version = 0

  function renderMatches(items, hint = '') {
    list.innerHTML =
      items
        .map(
          (item, index) =>
            `<button class="choice" data-index="${index}">
        <span>${escapeHTML(item.name)}<small>${number(item.per100.calories)} ккал · ${shortValues(item.per100)}</small></span>${icon('ChevronRight')}
      </button>`,
        )
        .join('') + (hint ? '<p class="hint">' + escapeHTML(hint) + '</p>' : '')
    list.onclick = (event) => {
      const row = event.target.closest('button')
      if (row) editFood(meal, items[row.dataset.index])
    }
  }

  function update(immediate = false) {
    clearTimeout(timer)
    const current = ++version
    const term = input.value.trim()
    const local = suggestions(term)
    list.scrollTop = 0
    renderMatches(local)
    if (!term || term.length < (immediate ? 2 : 3)) return
    const lookup = async () => {
      if (!input.isConnected || version !== current) return
      if (!local.length) renderMatches([], 'Ищем в каталоге…')
      try {
        const matches = await api('search?q=' + encodeURIComponent(term))
        if (!input.isConnected || version !== current) return
        const seen = new Set(local.map((food) => normalize(food.name)))
        const items = local.concat(matches.filter((food) => !seen.has(normalize(food.name))))
        renderMatches(items, items.length ? '' : 'Блюдо не найдено. Уточните запрос или введите данные вручную.')
      } catch (error) {
        if (input.isConnected && version === current) renderMatches(local, error.message)
      }
    }
    if (immediate) lookup()
    else timer = setTimeout(lookup, 500)
  }
  input.oninput = () => update()
  input.form.onsubmit = (event) => {
    event.preventDefault()
    input.blur()
    update(true)
  }
  input.focus()
  update()
}

function scanner(meal, query) {
  const live = Boolean(navigator.mediaDevices?.getUserMedia && window.isSecureContext)
  open(
    'Сканировать код',
    `<div class="stack">
    <p class="hint">Снимите QR-код, код маркировки или штрихкод целиком. Если QR-код ведёт на сайт, используйте штрихкод рядом с цифрами.</p>
    <video id="camera" muted playsinline hidden></video>
    <button id="take" class="primary">${icon('Camera')}${live ? 'Включить камеру' : 'Сфотографировать код'}</button>
    <input id="photo" type="file" accept="image/*" capture="environment" hidden>
    <input id="gallery" type="file" accept="image/*" hidden>
    <button id="upload" class="outline">${icon('Image')}Выбрать фото</button>
    <form class="row search">
      <input name="code" type="text" inputmode="numeric" pattern="[0-9]{8}|[0-9]{12,14}" required maxlength="14" placeholder="Цифры штрихкода" title="Введите 8, 12, 13 или 14 цифр" aria-label="Цифры штрихкода">
      <button type="submit" class="primary" aria-label="Найти по коду">${icon('Search')}</button>
    </form>
    <p class="hint" id="scan-state" role="status" hidden></p>
    <button id="back" class="text-btn">${icon('ArrowLeft')}К поиску</button>
  </div>`,
  )
  const video = $('#camera')
  const state = $('#scan-state')
  const take = $('#take')
  const form = $('dialog form')
  const controller = new AbortController()
  const { signal } = controller
  const stop = () => controller.abort()
  dialog.addEventListener('close', stop, { once: true, signal })
  $('#back').onclick = () => {
    stop()
    search(meal, query)
  }
  let busy = false
  async function read(getLabel, message) {
    if (busy) return
    busy = true
    $('#form-error').hidden = true
    state.hidden = false
    state.textContent = message
    const actions = [take, $('#upload'), form.querySelector('button')]
    actions.forEach((button) => (button.disabled = true))
    try {
      const label = await getLabel()
      if (signal.aborted) return
      let food = label
      if (label.code) {
        state.textContent = 'Ищем продукт по коду…'
        form.elements.code.value = label.code
        food = await api('product/' + label.code)
      }
      if (signal.aborted) return
      stop()
      editFood(meal, { ...food, grams: label.grams || food.grams || '', scanned: true })
    } catch (error) {
      if (!signal.aborted) showError(error)
    } finally {
      actions.forEach((button) => (button.disabled = false))
      state.hidden = true
      busy = false
    }
  }
  take.onclick = () => {
    if (live) read(() => scanVideo(video, signal), 'Наведите камеру на код')
    else $('#photo').click()
  }
  $('#upload').onclick = () => $('#gallery').click()
  for (const input of [$('#gallery'), $('#photo')]) {
    input.onchange = () => {
      const file = input.files[0]
      input.value = ''
      if (file) read(() => scanPhoto(file), 'Распознаём код…')
    }
  }
  form.onsubmit = (event) => {
    event.preventDefault()
    form.elements.code.blur()
    read(() => ({ code: form.elements.code.value }), 'Ищем продукт…')
  }
}

function scanHint(item) {
  if (!item.scanned) return ''
  const weight = item.grams
    ? 'Указан вес упаковки. Проверьте вес своей порции.'
    : 'Вес в граммах неизвестен. Укажите вес порции.'
  const name = item.category ? 'Подставлена категория продукта. Уточните название. ' : ''
  const missing = !item.name || Object.keys(item.per100).length < 4 ? ' Дополните пустые поля по этикетке.' : ''
  return '<p class="panel">' + name + weight + missing + '</p>'
}

function editFood(meal, item) {
  const editing = Boolean(item.id)
  open(
    editing ? 'Изменить блюдо' : 'Новое блюдо',
    `<form>
    ${scanHint(item)}
    <label>Название<input name="food" required maxlength="140" value="${escapeHTML(item.name)}" placeholder="Например, омлет"></label>
    <div class="fields">
      ${select('meal', 'Приём пищи', Object.fromEntries(Object.entries(meals).map(([k, v]) => [k, v[0]])), meal)}
      ${decimal('grams', 'Вес порции, г', item.grams ?? 100, 10000, 0.01)}
    </div>
    <h3>КБЖУ на 100 г</h3>
    ${nutritionInputs(item.per100)}
    <div class="panel" id="portion" aria-live="polite"></div>
    <div class="row">
      ${
        editing
          ? '<button class="outline danger" id="remove" type="button" aria-label="Удалить блюдо">' +
            icon('Trash2') +
            '</button>'
          : '<button class="outline" id="back" type="button" aria-label="Назад к поиску">' +
            icon('ArrowLeft') +
            '</button>'
      }
      <button type="submit" class="primary">${editing ? 'Сохранить' : 'Добавить в дневник'}</button>
    </div>
  </form>`,
  )
  const form = $('dialog form')
  function preview() {
    const values = readValues(form, false)
    const grams = readNumber(form, 'grams', false)
    for (const key of Object.keys(values)) values[key] *= grams / 100
    $('#portion').innerHTML =
      form.checkValidity() && grams > 0
        ? `<strong>В порции · ${number(values.calories)} ккал</strong>${shortValues(values)}`
        : 'Укажите вес порции и КБЖУ на 100 г'
  }
  preview()
  form.oninput = preview
  if (editing) {
    $('#remove').onclick = async (event) => {
      if (!confirm('Удалить блюдо «' + item.name + '»?')) return
      event.currentTarget.disabled = true
      try {
        await api('entries/' + item.id, 'DELETE')
        dialog.close()
        await loadDay(date)
      } catch (error) {
        if (form.isConnected) $('#remove').disabled = false
        showError(error)
      }
    }
  } else {
    $('#back').onclick = () => search(form.elements.meal.value, form.elements.food.value)
  }
  onSubmit(async (form) => {
    const entry = {
      date,
      meal: form.elements.meal.value,
      name: form.elements.food.value.trim(),
      grams: readNumber(form, 'grams'),
      per100: readValues(form),
    }
    await api(editing ? 'entries/' + item.id : 'entries', editing ? 'PUT' : 'POST', entry)
    dialog.close()
    await loadDay(date)
    notice(editing ? 'Изменения сохранены' : 'Блюдо добавлено')
  })
}

function goals(
  auto = !settings,
  profile = settings?.profile,
  values = settings?.goals ?? defaults,
) {
  const p = profile ?? {}
  const activity = {
    minimal: 'Минимальная · сидячая работа',
    light: 'Лёгкая · 1–3 тренировки в неделю',
    moderate: 'Средняя · 3–5 тренировок в неделю',
    high: 'Высокая · 6–7 тренировок в неделю',
    intense: 'Очень высокая · тяжёлый физический труд',
  }
  open(
    'Мои цели',
    `<div class="stack">
    <div class="tabs">
      <button id="auto" class="${auto ? 'active' : ''}">Рассчитать</button>
      <button id="manual" class="${auto ? '' : 'active'}">Вручную</button>
    </div>
    ${
      auto
        ? `<form>
      <div class="fields">
        ${select('sex', 'Пол', { female: 'Женский', male: 'Мужской' }, p.sex)}
        <label>Возраст, лет<input type="number" name="age" inputmode="numeric" min="18" max="100" required value="${p.age ?? ''}"></label>
        ${decimal('height', 'Рост, см', p.height, 250, 100)}
        ${decimal('weight', 'Вес, кг', p.weight, 350, 30)}
      </div>
      ${select('activity', 'Активность', activity, p.activity)}
      ${select('aim', 'Цель', { maintain: 'Поддержание веса', lose: 'Снижение веса (−10%)', gain: 'Набор веса (+10%)' }, p.aim)}
      <p class="hint">Ориентировочная норма для взрослых по формуле Миффлина — Сан Жеора. Доли калорий из белков, жиров и углеводов — 25%, 30% и 45%.</p>
      <button type="submit" class="primary">Рассчитать норму</button>
    </form>`
        : `<form>
      <p class="hint">Дневные цели можно изменить для каждого показателя.</p>
      ${nutritionInputs(values, true)}
      <button type="submit" class="primary">Сохранить цели</button>
    </form>`
    }
  </div>`,
  )
  $('#auto').onclick = () => goals(true, profile, values)
  $('#manual').onclick = () => goals(false, profile, values)
  onSubmit(async (form) => {
    if (auto) {
      const data = Object.fromEntries(new FormData(form))
      data.age = Number(data.age)
      data.height = readNumber(form, 'height')
      data.weight = readNumber(form, 'weight')
      const calculated = await api('calculate', 'POST', data)
      if (form.isConnected) goals(false, data, calculated)
      return
    }
    settings = await api('goals', 'PUT', { goals: readValues(form), profile })
    dialog.close()
    render()
    notice('Цели сохранены')
  })
}

let updateRequest
let updateInfo
const updateButton = $('#updates')

async function checkUpdates() {
  if (!updateRequest) {
    updateRequest = api('updates').then((info) => {
      updateInfo = info
      updateButton.classList.toggle('available', Boolean(info.download))
      updateButton.querySelector('span').textContent = info.download ? 'Обновить' : 'Обновления'
      return info
    }).finally(() => { updateRequest = null })
  }
  return updateRequest
}

function showUpdates() {
  const nativeUpdater = Boolean(window.RationUpdater?.install)
  open('Обновления', `<div class="stack">
    <p id="version"></p>
    <p class="hint" id="update-status" role="status"></p>
    <div class="track" id="update-track" hidden><div id="update-bar" style="width:0%"></div></div>
    <button class="primary" id="download" hidden>${nativeUpdater ? 'Установить обновление' : 'Скачать APK с GitHub'}</button>
    <button class="outline" id="check">Проверить обновления</button>
  </div>`)
  const version = $('#version')
  const status = $('#update-status')
  const track = $('#update-track')
  const bar = $('#update-bar')
  const download = $('#download')
  const check = $('#check')
  api('version').then((value) => { version.textContent = 'Рацион · версия ' + value }).catch(showError)

  window.__rationUpdateStatus = (state, detail) => {
    if (!status.isConnected) return
    if (state === 'downloading') {
      download.disabled = true
      check.disabled = true
      track.hidden = false
      const pct = Number(detail) || 0
      bar.style.width = pct + '%'
      status.textContent = `Загружаем обновление… ${pct}%`
    } else if (state === 'permission') {
      track.hidden = true
      download.disabled = false
      check.disabled = false
      status.textContent = 'Разрешите установку для «Рациона» — обновление продолжится автоматически.'
    } else if (state === 'installing') {
      bar.style.width = '100%'
      download.disabled = false
      check.disabled = false
      status.textContent = 'Подтвердите установку обновления в системном окне Android.'
    } else if (state === 'error') {
      track.hidden = true
      download.disabled = false
      check.disabled = false
      showError(Error(detail || 'Не удалось установить обновление.'))
    }
  }

  function display(info) {
    download.hidden = !info.download
    if (info.download) {
      status.textContent = nativeUpdater
        ? `Доступна версия ${info.latest}. Нажмите «Установить обновление» — приложение само загрузит новую версию и сохранит дневник.`
        : `Доступна версия ${info.latest}. Установите APK поверх текущего приложения, чтобы сохранить дневник.`
      download.onclick = async () => {
        $('#form-error').hidden = true
        if (nativeUpdater) {
          window.RationUpdater.install(info.download)
          return
        }
        try {
          if (window.__TAURI__) {
            await window.__TAURI__.core.invoke('plugin:opener|open_url', { url: info.download })
          } else {
            window.open(info.download, '_blank', 'noopener')
          }
        } catch {
          showError(Error('Не удалось открыть ссылку. Проверьте браузер на устройстве.'))
        }
      }
    } else {
      status.textContent = info.latest ? 'Новых версий для установки нет.' : 'На GitHub пока нет доступных выпусков.'
    }
  }

  check.onclick = async () => {
    check.disabled = true
    status.textContent = 'Проверяем GitHub Releases…'
    try {
      display(await checkUpdates())
    } catch (error) {
      status.textContent = error.message
    } finally {
      check.disabled = false
    }
  }
  if (updateInfo) display(updateInfo)
  else check.click()
}

updateButton.onclick = showUpdates

$('#close').onclick = () => dialog.close()
dialog.onclose = () => content.replaceChildren()
$('#prev').onclick = () => moveDay(-1)
$('#next').onclick = () => moveDay(1)
$('#date').onchange = (event) => {
  const input = event.target
  if (input.value && input.validity.valid) loadDay(input.value)
  else input.value = date
}
$('#date').onclick = (event) => {
  if (event.target.showPicker) {
    event.preventDefault()
    event.target.showPicker()
  }
}
$('#journal').onclick = () => {
  loadDay(today())
  window.scrollTo(0, 0)
}
const openPlan = createPlanModal({
  api,
  open,
  close: () => dialog.close(),
  showError,
  notice,
  icon,
  escapeHTML,
  number,
  shortValues,
  getDate: () => date,
  onApplied: () => loadDay(date),
})
$('#plan').onclick = openPlan
$('#history').onclick = () => history()
$('#goals').onclick = () => goals()
$('#add').onclick = () => {
  const hour = new Date().getHours()
  search(hour < 11 ? 'breakfast' : hour < 16 ? 'lunch' : hour < 21 ? 'dinner' : 'snack')
}
$('#meals').onclick = (event) => {
  const button = event.target.closest('button')
  if (!button) return
  if (button.dataset.add) return search(button.dataset.add)
  const item = day.items.find((item) => item.id === Number(button.dataset.id))
  editFood(item.meal, item)
}

async function refresh() {
  if ((day && document.hidden) || dialog.open) return
  const version = requestID
  try {
    const saved = await api('goals')
    if (version !== requestID || dialog.open) return
    const currentDay = today()
    const key = date === lastToday ? currentDay : date
    lastToday = currentDay
    settings = saved
    await loadDay(key)
  } catch (error) {
    showError(error)
  }
}

await refresh()
checkUpdates().catch(() => {})
document.addEventListener('visibilitychange', refresh)
setInterval(() => {
  if (lastToday !== today()) refresh()
}, 60000)
