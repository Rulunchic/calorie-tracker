const mealNames = {
  breakfast: 'Завтрак',
  lunch: 'Обед',
  dinner: 'Ужин',
  snack: 'Перекус',
}

export function createPlanModal({ api, open, close, showError, notice, icon, escapeHTML, number, shortValues, getDate, onApplied }) {
  let state = null
  let activeTab = 'plan'
  let viewMode = 'days'
  let activeDay = 1
  let foundStores = []
  let lastQuery = ''

  function catalogURL(store) {
    return store?.shopId
      ? 'https://chizhik.club/catalog/?shopId=' + encodeURIComponent(store.shopId)
      : 'https://chizhik.club/catalog/'
  }

  async function openExternal(url) {
    try {
      if (window.__TAURI__) {
        await window.__TAURI__.core.invoke('plugin:opener|open_url', { url })
      } else {
        window.open(url, '_blank', 'noopener')
      }
    } catch {
      showError(Error('Не удалось открыть сайт. Проверьте браузер на устройстве.'))
    }
  }

  async function loadAndRender(tab = activeTab) {
    activeTab = tab
    open('План · Чижик', '<p class="hint">Загружаем данные…</p>')
    try {
      state = await api('chizhik')
      render()
    } catch (error) {
      showError(error)
    }
  }

  function render() {
    const store = state.store
    const plan = state.plan
    const tabsHTML = `<div class="tabs">
      <button type="button" data-tab="plan" class="${activeTab === 'plan' ? 'active' : ''}">План</button>
      <button type="button" data-tab="store" class="${activeTab === 'store' ? 'active' : ''}">Магазин</button>
      <button type="button" data-tab="prices" class="${activeTab === 'prices' ? 'active' : ''}">Цены</button>
    </div>`

    let bodyHTML = ''
    if (activeTab === 'plan') {
      bodyHTML = renderPlanTab(store, plan)
    } else if (activeTab === 'store') {
      bodyHTML = renderStoreTab(store)
    } else {
      bodyHTML = renderPricesTab(store, state.items)
    }

    open('План на 5 дней · Чижик', `<div class="stack">${tabsHTML}${bodyHTML}</div>`)
    bindEvents()
  }

  function renderPlanTab(store, plan) {
    const storeLine = store.city && !store.address.includes(store.city)
      ? `${store.city}, ${store.address}`
      : store.address
    let planHTML = '<p class="hint">Укажите бюджет на 5 дней и нажмите «Составить» — подберём меню из ассортимента «Чижика» под вашу норму КБЖУ и соберём список покупок.</p>'

    if (plan) {
      const warnClass = plan.withinBudget ? '' : ' plan-warn'
      const statusText = plan.withinBudget
        ? `Корзина: ${number(plan.totalCost, 0)} ₽ из ${number(plan.budget, 0)} ₽ · ${escapeHTML(plan.tier)}`
        : `Минимум: ${number(plan.totalCost, 0)} ₽ (бюджет ${number(plan.budget, 0)} ₽)`

      const subTabs = `<div class="tabs">
        <button type="button" data-view="days" class="${viewMode === 'days' ? 'active' : ''}">Меню (5 дней)</button>
        <button type="button" data-view="shopping" class="${viewMode === 'shopping' ? 'active' : ''}">Покупки (${plan.shopping.length})</button>
      </div>`

      let detailHTML = ''
      if (viewMode === 'days') {
        const dayObj = plan.days[Math.min(activeDay, plan.days.length) - 1] || plan.days[0]
        const pills = plan.days
          .map((d) => `<button type="button" data-day="${d.day}" class="${d.day === dayObj.day ? 'active' : ''}">День ${d.day}</button>`)
          .join('')
        const mealsHTML = ['breakfast', 'lunch', 'dinner', 'snack']
          .map((mealKey) => {
            const list = dayObj.items.filter((it) => it.meal === mealKey)
            if (!list.length) return ''
            const kcal = list.reduce((s, it) => s + it.total.calories, 0)
            return `<div class="plan-meal">
              <div class="plan-meal-head"><span>${mealNames[mealKey]}</span><span>${number(kcal, 0)} ккал</span></div>
              ${list
                .map(
                  (it) => `<div class="plan-item">
                    <span>${escapeHTML(it.name)}<small>${number(it.total.calories, 0)} ккал · ${shortValues(it.total)}</small></span>
                    <b>${number(it.grams, 0)} г</b>
                  </div>`,
                )
                .join('')}
            </div>`
          })
          .join('')

        detailHTML = `<div class="day-pills">${pills}</div>
          <p class="hint">День ${dayObj.day}: <b>${number(dayObj.total.calories, 0)} ккал</b> · ${shortValues(dayObj.total)}</p>
          <div class="scroll-list">${mealsHTML}</div>
          <button type="button" id="apply-day" class="primary">Добавить День ${dayObj.day} в дневник</button>`
      } else {
        const rows = plan.shopping
          .map((s) => {
            const qty = s.weighted
              ? `${number(s.buyGrams / 1000, 1)} кг (${number(s.unitPrice, 0)} ₽/кг)`
              : `${s.packs} шт × ${number(s.packGrams, 0)} г (${number(s.unitPrice, 0)} ₽)`
            return `<div class="plan-item">
              <span>${escapeHTML(s.name)}<small>Нужно ${number(s.needGrams, 0)} г · купить: ${qty}</small></span>
              <b>${number(s.totalCost, 0)} ₽</b>
            </div>`
          })
          .join('')
        detailHTML = `<div class="scroll-list"><div class="plan-meal">${rows}</div></div>`
      }

      planHTML = `<div class="panel${warnClass}">
          <strong>${statusText}</strong>
          В среднем в день: ${number(plan.dailyAvg.calories, 0)} ккал · ${shortValues(plan.dailyAvg)}
          ${plan.note ? `<div style="margin-top:6px">${escapeHTML(plan.note)}</div>` : ''}
        </div>
        ${subTabs}
        ${detailHTML}`
    }

    return `<div class="store-bar">
        <div>
          <strong>${escapeHTML(store.name)}</strong>
          <small>${escapeHTML(storeLine)}</small>
        </div>
        <button type="button" id="pick-store" class="outline">${icon('MapPin')}Сменить</button>
      </div>
      <form id="plan-form">
        <label>Бюджет на 5 дней, ₽
          <div class="row">
            <input name="budget" type="number" inputmode="numeric" min="500" max="50000" step="50" value="${Math.round(state.budget || 2500)}" required>
            <button type="submit" class="primary">Составить</button>
            ${plan ? `<button type="button" id="reroll" class="outline" aria-label="Другой вариант">${icon('RefreshCw')}</button>` : ''}
          </div>
        </label>
      </form>
      ${planHTML}`
  }

  function renderStoreTab(store) {
    const storeLine = store.city && !store.address.includes(store.city)
      ? `${store.city}, ${store.address}`
      : store.address
    const listHTML = foundStores.length
      ? `<div class="scroll-list">${foundStores
          .map(
            (s, idx) => `<button type="button" class="choice" data-store-idx="${idx}">
              <span>${escapeHTML(s.address)}<small>${escapeHTML(s.city || 'Чижик')}${s.shopId ? ` · #${escapeHTML(s.shopId)}` : ''}${s.distanceKm ? ` · ${number(s.distanceKm, 1)} км` : ''}</small></span>
              ${s.id === store.id ? icon('Check') : icon('MapPin')}
            </button>`,
          )
          .join('')}</div>`
      : '<p class="hint">Введите город, улицу или вставьте ссылку вида chizhik.club/catalog/?shopId=42982. У каждого магазина сохраняются свои цены.</p>'

    return `<div class="panel">
        <strong>Выбранный магазин</strong>
        ${escapeHTML(store.name)} — ${escapeHTML(storeLine)}${store.shopId ? ` (shopId ${escapeHTML(store.shopId)})` : ''}
      </div>
      ${store.shopId ? '<button type="button" class="outline open-catalog">Открыть каталог этого Чижика на chizhik.club</button>' : ''}
      <form id="store-search-form" class="row search">
        <input name="q" type="search" placeholder="Город, адрес или ссылка chizhik.club" value="${escapeHTML(lastQuery)}" required minlength="2">
        <button type="submit" class="primary" aria-label="Найти магазины">${icon('Search')}</button>
      </form>
      ${listHTML}
      <form id="custom-store-form" class="plan-meal">
        <div class="plan-meal-head"><span>Нет магазина в списке? Добавить вручную</span></div>
        <input name="address" placeholder="Адрес, например: Добровольческая ул., 6" required minlength="3">
        <input name="shopId" placeholder="Ссылка chizhik.club или shopId (необязательно)">
        <button type="submit" class="outline">Сохранить свой магазин</button>
      </form>`
  }

  function renderPricesTab(store, items) {
    const groups = new Map()
    for (const item of items) {
      if (!groups.has(item.category)) groups.set(item.category, [])
      groups.get(item.category).push(item)
    }
    const groupsHTML = [...groups.entries()]
      .map(
        ([cat, list]) => `<div class="price-group">
          <h3>${escapeHTML(cat)}</h3>
          ${list
            .map(
              (it) => `<div class="price-row">
                <div>
                  ${escapeHTML(it.name)}
                  <small>${it.weighted ? 'Цена за 1 кг' : `Упаковка ${number(it.packGrams, 0)} г`}${it.custom ? ' · изменено' : ''}</small>
                </div>
                <input type="number" inputmode="decimal" step="0.5" min="1" max="20000" data-price-id="${escapeHTML(it.id)}" value="${it.price}" aria-label="Цена ${escapeHTML(it.name)}">
              </div>`,
            )
            .join('')}
        </div>`,
      )
      .join('')

    const source = state.priceSource || ''
    const status = state.priceStatus || ''
    const shopHint = store.shopId
      ? `Цены берутся для магазина с shopId ${escapeHTML(store.shopId)}.`
      : 'Магазин без shopId: автообновление цен недоступно. Выберите магазин Чижика или введите цены вручную.'
    return `<p class="hint">План обновляет цены из источника для выбранного магазина Чижика. Если источник недоступен — используются последние сохранённые цены. Ручные значения остаются резервным вариантом.</p>
      <form id="source-form" class="stack">
        <label>
          Источник цен (HTTPS URL с JSON вида {"oats": 55}; {shopId} заменяется на магазин)
          <input id="price-source" type="url" placeholder="https://…/prices/{shopId}.json" value="${escapeHTML(source)}">
        </label>
        <div class="row">
          <button type="submit" class="primary">Сохранить и обновить цены</button>
          <button type="button" id="clear-source" class="outline">Отключить автообновление</button>
        </div>
      </form>
      ${status ? `<p class="hint" id="source-status">${escapeHTML(status)}</p>` : ''}
      <p class="hint">${shopHint} Для «${escapeHTML(store.address || store.name)}». Можно вручную скорректировать цены и сохранить — план пересчитается по ним.</p>
      <button type="button" class="outline open-catalog">Посмотреть цены на chizhik.club</button>
      <form id="prices-form">
        <div class="scroll-list">${groupsHTML}</div>
        <div class="row">
          <button type="button" id="reset-prices" class="outline">Сбросить ручные цены</button>
          <button type="submit" class="primary">Сохранить цены</button>
        </div>
      </form>`
  }

  function bindEvents() {
    document.querySelectorAll('dialog [data-tab]').forEach((btn) => {
      btn.onclick = () => {
        activeTab = btn.dataset.tab
        render()
      }
    })

    const pickStore = document.querySelector('#pick-store')
    if (pickStore) {
      pickStore.onclick = () => {
        activeTab = 'store'
        render()
      }
    }

    document.querySelectorAll('dialog .open-catalog').forEach((btn) => {
      btn.onclick = () => openExternal(catalogURL(state.store))
    })

    const customStoreForm = document.querySelector('#custom-store-form')
    if (customStoreForm) {
      customStoreForm.onsubmit = async (e) => {
        e.preventDefault()
        const address = customStoreForm.address.value.trim()
        const shopId = customStoreForm.shopId.value.trim()
        const btn = customStoreForm.querySelector('[type=submit]')
        btn.disabled = true
        try {
          state = await api('chizhik/store', 'PUT', { name: 'Чижик', address, shopId })
          activeTab = 'plan'
          render()
          notice('Магазин добавлен и выбран')
        } catch (error) {
          showError(error)
          btn.disabled = false
        }
      }
    }

    const planForm = document.querySelector('#plan-form')
    if (planForm) {
      const submitPlan = async (seed) => {
        const budget = Number(planForm.budget.value)
        const btn = planForm.querySelector('[type=submit]')
        btn.disabled = true
        try {
          if (state?.priceSource) {
            btn.textContent = 'Обновляем цены…'
            state = await api('chizhik')
          }
          state.plan = await api('chizhik/plan', 'POST', { budget, seed })
          state.budget = budget
          activeDay = 1
          render()
        } catch (error) {
          showError(error)
        } finally {
          if (btn.isConnected) btn.disabled = false
        }
      }
      planForm.onsubmit = (e) => {
        e.preventDefault()
        submitPlan(0)
      }
      const reroll = document.querySelector('#reroll')
      if (reroll) {
        reroll.onclick = () => submitPlan(((state.plan?.seed ?? 0) + 1) % 5)
      }
    }

    document.querySelectorAll('dialog [data-view]').forEach((btn) => {
      btn.onclick = () => {
        viewMode = btn.dataset.view
        render()
      }
    })

    document.querySelectorAll('dialog [data-day]').forEach((btn) => {
      btn.onclick = () => {
        activeDay = Number(btn.dataset.day)
        render()
      }
    })

    const applyDay = document.querySelector('#apply-day')
    if (applyDay) {
      applyDay.onclick = async () => {
        applyDay.disabled = true
        try {
          const count = await api('chizhik/apply', 'POST', { date: getDate(), day: activeDay })
          close()
          await onApplied()
          notice(`Добавлено блюд из Дня ${activeDay}: ${count}`)
        } catch (error) {
          showError(error)
          applyDay.disabled = false
        }
      }
    }

    const storeForm = document.querySelector('#store-search-form')
    if (storeForm) {
      storeForm.onsubmit = async (e) => {
        e.preventDefault()
        const q = storeForm.q.value.trim()
        if (q.length < 2) return
        lastQuery = q
        const btn = storeForm.querySelector('[type=submit]')
        btn.disabled = true
        try {
          foundStores = await api('chizhik/stores?q=' + encodeURIComponent(q))
          render()
          if (!foundStores.length) {
            showError(Error('Магазины «Чижик» по этому запросу не найдены. Попробуйте указать только город.'))
          }
        } catch (error) {
          showError(error)
        } finally {
          if (btn.isConnected) btn.disabled = false
        }
      }
    }

    document.querySelectorAll('dialog [data-store-idx]').forEach((btn) => {
      btn.onclick = async () => {
        const chosen = foundStores[Number(btn.dataset.storeIdx)]
        if (!chosen) return
        btn.disabled = true
        try {
          state = await api('chizhik/store', 'PUT', chosen)
          activeTab = 'plan'
          render()
          notice('Магазин выбран')
        } catch (error) {
          showError(error)
          btn.disabled = false
        }
      }
    })

    const sourceForm = document.querySelector('#source-form')
    if (sourceForm) {
      const saveSource = async (sourceUrl) => {
        const submit = sourceForm.querySelector('[type=submit]')
        submit.disabled = true
        try {
          await api('chizhik/source', 'PUT', { sourceUrl })
          state = await api('chizhik')
          notice(sourceUrl ? 'Источник цен подключён, цены обновлены' : 'Автообновление отключено')
        } catch (error) {
          showError(error)
          submit.disabled = false
        }
      }
      sourceForm.onsubmit = (e) => {
        e.preventDefault()
        saveSource(sourceForm.querySelector('#price-source').value.trim())
      }
      const clearSource = document.querySelector('#clear-source')
      if (clearSource) clearSource.onclick = () => saveSource('')
    }

    const pricesForm = document.querySelector('#prices-form')
    if (pricesForm) {
      pricesForm.onsubmit = async (e) => {
        e.preventDefault()
        const prices = {}
        pricesForm.querySelectorAll('[data-price-id]').forEach((input) => {
          const val = Number(String(input.value).replace(',', '.'))
          if (Number.isFinite(val) && val > 0) prices[input.dataset.priceId] = val
        })
        const btn = pricesForm.querySelector('[type=submit]')
        btn.disabled = true
        try {
          state = await api('chizhik/prices', 'PUT', { prices })
          if (state.plan) {
            state.plan = await api('chizhik/plan', 'POST', { budget: state.budget, seed: state.plan.seed || 0 })
          }
          activeTab = 'plan'
          render()
          notice('Цены магазина сохранены')
        } catch (error) {
          showError(error)
          btn.disabled = false
        }
      }
      const resetBtn = document.querySelector('#reset-prices')
      if (resetBtn) {
        resetBtn.onclick = async () => {
          resetBtn.disabled = true
          try {
            state = await api('chizhik/prices', 'PUT', { reset: true })
            render()
            notice('Ручные цены сброшены к базовым')
          } catch (error) {
            showError(error)
            resetBtn.disabled = false
          }
        }
      }
    }
  }

  return () => loadAndRender('plan')
}
