const canvas = document.querySelector('canvas')
const fallback = document.querySelector('#fallback')
const dots = document.querySelector('#dots')
const spin = document.querySelector('#spin')
const names = { salad: 'Боул', pancakes: 'Панкейки', burger: 'Бургер', sushi: 'Суши', apple: 'Яблоко' }
let scene
let angle = 0.22
let tilt = 0
let playing = !matchMedia('(prefers-reduced-motion: reduce)').matches
let visible = false
let drag
let previous = 0
let frame

function select(name) {
  dots.querySelectorAll('button').forEach((button) => {
    const active = name === button.dataset.name
    button.classList.toggle('active', active)
    button.setAttribute('aria-pressed', active)
  })
  fallback.src = '/' + name + '.webp'
  fallback.alt = names[name]
  angle = name === 'sushi' ? -0.25 : 0.22
  tilt = 0
  scene?.select(name)
  scene?.draw(angle)
}

for (const [name, title] of Object.entries(names)) {
  const button = document.createElement('button')
  button.title = title
  button.dataset.name = name
  button.onclick = () => select(name)
  dots.append(button)
}
select('salad')

function animate(time) {
  const elapsed = Math.min(time - previous, 100)
  if (elapsed >= 32) {
    previous = time
    angle += elapsed * 0.00029
    scene.draw(angle, tilt)
  }
  frame = requestAnimationFrame(animate)
}

function updateAnimation() {
  spin.setAttribute('aria-label', playing ? 'Остановить вращение' : 'Вращать блюдо')
  spin.querySelector('use').setAttribute('href', '/icons.svg#' + (playing ? 'Pause' : 'Play'))
  cancelAnimationFrame(frame)
  if (playing && visible && !drag && !document.hidden) frame = requestAnimationFrame(animate)
}

async function start() {
  if (!canvas.getContext('webgl2', { alpha: true, antialias: true })) return
  const { studio } = await import('./models.js')
  scene = studio(canvas)
  const resize = () => {
    scene.resize(Math.min(720, Math.round(canvas.parentElement.clientWidth * Math.min(2, devicePixelRatio))))
    scene.draw(angle, tilt)
  }
  scene.select(dots.querySelector('.active').dataset.name)
  resize()
  canvas.hidden = spin.hidden = false
  fallback.hidden = true
  new ResizeObserver(resize).observe(canvas.parentElement)
  new IntersectionObserver(([entry]) => {
    visible = entry.isIntersecting
    updateAnimation()
  }).observe(canvas)
  document.addEventListener('visibilitychange', updateAnimation)
  spin.onclick = () => {
    playing = !playing
    updateAnimation()
  }
  canvas.onpointerdown = (event) => {
    canvas.setPointerCapture(event.pointerId)
    drag = { x: event.clientX, y: event.clientY, angle, tilt }
    updateAnimation()
  }
  canvas.onpointermove = (event) => {
    if (!drag) return
    angle = drag.angle + (event.clientX - drag.x) * 0.023
    tilt = Math.max(-0.55, Math.min(0.65, drag.tilt + (event.clientY - drag.y) * 0.01))
    scene.draw(angle, tilt)
  }
  canvas.onlostpointercapture = () => {
    drag = null
    updateAnimation()
  }
}
start().catch(() => {
  fallback.hidden = false
  canvas.hidden = spin.hidden = true
})
