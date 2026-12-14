// Decode photos on the device. Only the product number is sent to the catalog.
const retailCode = /^(?:\d{8}|\d{12,14})$/
const limits = { calories: 1000, protein: 100, fat: 100, carbs: 100 }

function validWeight(grams) {
  return Number.isFinite(grams) && grams >= 0.01 && grams <= 10000 ? grams : undefined
}

function jsonLabel(text) {
  let data
  try {
    data = JSON.parse(text)
  } catch {
    return null
  }
  const grams = validWeight(data.grams ?? data.weight ?? data.вес)
  const code = String(data.gtin ?? data.barcode ?? '')
  const lookup = retailCode.test(code) ? { code, grams } : null
  const name = data.name ?? data.название
  if (typeof name !== 'string' || !/[а-яё]/i.test(name) || !/^[а-яё0-9 %.,:()«»"'+/–—-]{1,140}$/i.test(name))
    return lookup
  const values = data.per100 ?? data
  const labels = { calories: 'ккал', protein: 'белки', fat: 'жиры', carbs: 'углеводы' }
  const per100 = {}
  for (const [key, max] of Object.entries(limits)) {
    const value = values[key] ?? values[labels[key]]
    if (!Number.isFinite(value) || value < 0 || value > max) return lookup
    per100[key] = value
  }
  return { name: name.trim(), grams, per100 }
}

export function parseLabel(raw) {
  const text = raw.trim()
  if (text.startsWith('{')) return jsonLabel(text)
  if (retailCode.test(text)) return { code: text }

  // GS1 AI 01 identifies a product. AI 310n stores net kilograms with n decimals.
  let code, weight
  if (/^https?:\/\//i.test(text)) {
    let url
    try {
      url = new URL(text)
    } catch {
      return null
    }
    code =
      url.pathname.match(/\/(?:01|product|produit)\/(\d+)(?:\/|$)/)?.[1] ??
      url.searchParams.get('gtin') ??
      url.searchParams.get('01')
    weight = text.match(/[/?&]310([0-5])(?:=|\/)(\d{6})(?:[&#/]|$)/)
  } else {
    const gs1 = text.match(/^(?:\]d2|\]C1)?(?:01|\(01\))(\d{14})(.*)$/s)
    if (!gs1) return null
    code = gs1[1]
    weight = gs1[2].match(/(?:^|\x1d|\()310([0-5])\)?(\d{6})/)
  }
  if (!retailCode.test(code)) return null
  const grams = weight ? validWeight((Number(weight[2]) * 1000) / 10 ** Number(weight[1])) : undefined
  return { code, grams }
}

let reader
async function decode(image) {
  if (!reader) {
    reader = await import('./zxing.min.js')
    reader.prepareZXingModule({ overrides: { locateFile: () => '/zxing_reader.wasm' } })
  }
  const results = await reader.readBarcodes(image, {
    formats: ['QRCode', 'DataMatrix', 'EANUPC', 'Code128', 'ITF'],
    textMode: 'Plain',
    maxNumberOfSymbols: 5,
  })
  if (!results.length) return null
  const labels = results.map((result) => parseLabel(result.text)).filter(Boolean)
  if (!labels.length)
    throw Error('Код прочитан, но в нём нет данных продукта. Попробуйте полосатый штрихкод на упаковке.')
  return labels.find((item) => item.grams) ?? labels[0]
}

function pixels(source, width, height, maxDimension) {
  const scale = Math.min(1, maxDimension / Math.max(width, height))
  const canvas = document.createElement('canvas')
  canvas.width = width * scale
  canvas.height = height * scale
  const context = canvas.getContext('2d')
  context.drawImage(source, 0, 0, canvas.width, canvas.height)
  return context.getImageData(0, 0, canvas.width, canvas.height)
}

export async function scanPhoto(file) {
  const image = new Image()
  image.src = URL.createObjectURL(file)
  try {
    await image.decode()
  } catch {
    throw Error('Не удалось открыть фото. Попробуйте другой снимок.')
  } finally {
    URL.revokeObjectURL(image.src)
  }
  const result = await decode(pixels(image, image.naturalWidth, image.naturalHeight, 2400))
  if (!result) throw Error('Код не распознан. Снимите его крупнее, целиком и без бликов.')
  return result
}

export async function scanVideo(video, signal) {
  const stream = await navigator.mediaDevices
    .getUserMedia({
      video: { facingMode: { ideal: 'environment' }, width: { ideal: 1280 } },
    })
    .catch(() => {
      throw Error('Камера недоступна. Разрешите доступ или выберите снимок.')
    })
  const stop = () => {
    stream.getTracks().forEach((track) => track.stop())
    video.srcObject = null
    video.hidden = true
  }
  signal.addEventListener('abort', stop, { once: true })
  try {
    if (signal.aborted) return
    video.srcObject = stream
    video.hidden = false
    await video.play()
    while (!signal.aborted) {
      if (video.readyState >= 2) {
        const label = await decode(pixels(video, video.videoWidth, video.videoHeight, 1280))
        if (label) return label
      }
      await new Promise((resolve) => setTimeout(resolve, 240))
    }
  } finally {
    signal.removeEventListener('abort', stop)
    stop()
  }
}
