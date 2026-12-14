import * as T from './three.min.js'

const circle = 2 * Math.PI
const radians = (degrees) => (degrees * Math.PI) / 180

function place(parent, object, x, y, z, pitch = 0, yaw = 0, roll = 0) {
  object.position.set(x, y, z)
  object.rotation.set(pitch, yaw, roll, 'YXZ')
  parent.add(object)
  return object
}

function shape(parent, geometry, color, ...pose) {
  const material = new T.MeshStandardMaterial({ color, flatShading: true, roughness: 0.84, side: T.DoubleSide })
  const object = new T.Mesh(geometry, material)
  object.castShadow = object.receiveShadow = true
  return place(parent, object, ...pose)
}

function oval(parent, color, x, y, z, width, height, depth, detail = 1) {
  const object = shape(parent, new T.IcosahedronGeometry(1, detail), color, x, y, z)
  object.scale.set(width, height, depth)
  return object
}

function box(parent, color, width, height, depth, radius, ...pose) {
  return shape(parent, new T.RoundedBoxGeometry(width, height, depth, 1, radius), color, ...pose)
}

function lathe(parent, color, profile, segments = 16) {
  const points = profile.map(([x, y]) => new T.Vector2(x, y))
  return shape(parent, new T.LatheGeometry(points, segments), color, 0, 0, 0)
}

function ring(parent, color, radius, thickness, ...pose) {
  return shape(parent, new T.TorusGeometry(radius, thickness, 5, 16), color, ...pose)
}

function salad(root) {
  lathe(
    root,
    '#fffaf0',
    [
      [0, -1.05],
      [0.72, -1.05],
      [0.78, -1.01],
      [0.8, -0.94],
      [1.12, -0.78],
      [1.4, -0.54],
      [1.59, -0.2],
      [1.67, 0.12],
      [1.65, 0.17],
      [1.58, 0.17],
      [1.52, -0.08],
      [1.36, -0.41],
      [0, -0.88],
    ],
    20,
  )
  oval(root, '#68852f', 0, 0.04, 0, 1.55, 0.46, 1.55, 2)
  const greens = ['#80ad30', '#a4cb41', '#43893d', '#68ac38', '#b7d950']
  for (let i = 0; i < 19; i++) {
    const branch = place(root, new T.Group(), 0, 0, 0, 0, (i * circle) / 19)
    const leaf = place(
      branch,
      new T.Group(),
      0,
      0.2 + 0.07 * Math.cos(i * 3),
      1.28,
      -0.5 - 0.23 * Math.sin(i * 7),
      0.28 * Math.cos(i),
      0.55 * Math.sin(i * 5),
    )
    const color = greens[i % greens.length]
    oval(leaf, color, 0, 0, 0, 0.32, 0.13, 0.51)
    for (const side of [-1, 1]) {
      oval(leaf, color, side * 0.19, 0.05, 0.15, 0.16, 0.1, 0.29, 0).rotation.y = side * 0.5
    }
  }

  const fish = place(root, new T.Group(), -0.44, 0.51, 0.52, 0.2, -0.42, 0.16)
  for (let i = 0; i < 4; i++) {
    const piece = place(fish, new T.Group(), i * 0.29 - 0.44, 0, 0, 0, 0, -0.32)
    box(piece, i % 2 ? '#ff7950' : '#ff875e', 0.32, 0.43, 0.97, 0.075, 0, 0, 0)
    for (let j = -1; j <= 1; j++) {
      box(piece, '#ffd4ad', 0.28, 0.017, 0.048, 0.006, 0, 0.213, j * 0.26, 0, 0.42)
    }
  }
  const avocado = place(root, new T.Group(), 0.75, 0.47, 0.4, 0.22, 0.67, -0.26)
  for (let i = 0; i < 5; i++) {
    const slice = place(avocado, new T.Group(), i * 0.18 - 0.36, 0, 0.06 * i, 0, 0, -0.55)
    oval(slice, '#75a532', 0, 0, 0, 0.15, 0.34, 0.58)
    oval(slice, '#d2ea65', -0.055, 0.025, 0, 0.14, 0.32, 0.56)
  }
  const egg = place(root, new T.Group(), -0.43, 0.6, -0.55, 0.57, -0.32, 0.23)
  oval(egg, '#fff9e6', 0, 0, 0, 0.49, 0.28, 0.61, 2)
  oval(egg, '#ffb713', 0, 0.245, 0.07, 0.29, 0.125, 0.3)
  for (const [x, y, z] of [
    [0.35, 0.54, -0.92],
    [0.97, 0.42, -0.6],
    [0.49, 0.7, -0.32],
    [-1.16, 0.4, -0.16],
    [-1.07, 0.51, 0.27],
  ]) {
    oval(root, '#f43c26', x, y, z, 0.32, 0.31, 0.32)
    for (let i = 0; i < 3; i++) {
      oval(root, '#4d8722', x, y + 0.29, z, 0.05, 0.04, 0.17, 0).rotation.y = i
    }
  }
  for (let i = 0; i < 3; i++) {
    ring(root, '#c67aaa', 0.27, 0.044, 0.06 + i * 0.13, 0.81 + i * 0.012, -0.02 + i * 0.08, 1.15, -0.7)
  }
}

function pancakes(root) {
  lathe(root, '#fffdf5', [
    [0, -0.84],
    [1, -0.84],
    [1.75, -0.57],
    [1.72, -0.49],
    [1.2, -0.62],
    [0, -0.62],
  ])
  for (let i = 0; i < 4; i++) {
    const layer = place(root, new T.Group(), 0.05 * Math.cos(i * 4), i * 0.31 - 0.6, 0.04 * Math.sin(i), 0, i)
    lathe(layer, '#f3b14e', [
      [0, 0],
      [1.13, 0],
      [1.24, 0.07],
      [1.26, 0.19],
      [1.18, 0.31],
      [0, 0.31],
    ])
    lathe(layer, '#ce6d22', [
      [1.225, 0.24],
      [1.18, 0.32],
      [0, 0.32],
    ])
  }
  box(root, '#ffe577', 0.66, 0.17, 0.62, 0.05, 0, 0.74, 0, 0, -0.42)
  for (const [x, z] of [
    [-0.44, 0.5],
    [-0.7, 0.24],
    [0.63, -0.48],
    [0.82, -0.1],
  ]) {
    oval(root, '#444078', x, 0.82, z, 0.21, 0.2, 0.21)
  }
  oval(root, '#ed3733', 0.34, 0.86, 0.53, 0.34, 0.31, 0.32)
}

function burger(root) {
  lathe(root, '#ed9137', [
    [0, -1],
    [1.11, -1],
    [1.32, -0.85],
    [1.33, -0.61],
    [1.24, -0.54],
    [0, -0.54],
  ])
  lathe(root, '#723721', [
    [0, -0.55],
    [1.31, -0.55],
    [1.43, -0.45],
    [1.41, -0.23],
    [1.32, -0.12],
    [0, -0.12],
  ])
  box(root, '#ffb919', 2.24, 0.13, 2.25, 0.055, 0, -0.08, 0, 0, 0.52)
  shape(root, new T.CylinderGeometry(1.34, 1.34, 0.22, 16), '#e4331b', 0, 0.1, 0)
  for (let i = 0; i < 13; i++) {
    const angle = (i * circle) / 13
    oval(
      root,
      i % 2 ? '#6ba326' : '#91c832',
      Math.sin(angle) * 1.12,
      0.26,
      Math.cos(angle) * 1.12,
      0.51,
      0.16,
      0.48,
      0,
    ).rotation.z = 0.28 * Math.cos(i * 3)
  }
  lathe(root, '#f39933', [
    [0, 0.33],
    [1.34, 0.33],
    [1.43, 0.4],
    [1.39, 0.63],
    [1.19, 0.9],
    [0.81, 1.08],
    [0.44, 1.16],
    [0, 1.18],
  ])
  for (let i = 1; i < 30; i++) {
    const r = 0.21 * Math.sqrt(i)
    oval(
      root,
      '#fff2b6',
      Math.cos(i * 2.4) * r,
      1.21 - 0.187 * r * r,
      Math.sin(i * 2.4) * r,
      0.05,
      0.035,
      0.11,
      0,
    ).rotation.y = i
  }
}

function sushi(root) {
  root.rotation.y = -0.42
  for (const sign of [-1, 1]) {
    const piece = place(root, new T.Group(), sign * 0.65, -0.22, 0, 0, 0.2)
    box(piece, '#fffbef', 1.14, 0.93, 2.15, 0.37, 0, 0, 0)
    box(piece, '#ff7754', 1.21, 0.42, 2.36, 0.18, 0, 0.52, 0)
    for (let i = -2; i <= 2; i++) {
      box(piece, '#ffccab', 1.02, 0.025, 0.085, 0.01, 0, 0.727, i * 0.37, 0, 0.27)
    }
    box(piece, '#233d33', 1.245, 1.22, 0.49, 0.17, 0, 0.155, 0)
  }
}

function apple(root) {
  root.rotation.z = -0.19
  lathe(
    root,
    '#e83825',
    [
      [0, -0.9],
      [0.46, -1.12],
      [0.84, -1],
      [1.18, -0.37],
      [1.31, 0.26],
      [1.18, 0.68],
      [0.87, 0.93],
      [0.55, 1],
      [0.15, 0.79],
      [0, 0.7],
    ],
    12,
  )
  shape(root, new T.CylinderGeometry(0.066, 0.096, 0.82, 6), '#673821', 0.09, 1.08, 0, 0, 0, -0.27)
  oval(root, '#68a52a', -0.38, 1.39, 0, 0.59, 0.17, 0.31, 0).rotation.z = -0.4
}

export const models = { salad, pancakes, burger, sushi, apple }

export function studio(canvas) {
  const renderer = new T.WebGLRenderer({ canvas, alpha: true, antialias: true })
  const scene = new T.Scene()
  const camera = new T.OrthographicCamera(-2, 2, 2, -2, 0.1, 40)
  const group = new T.Group()
  scene.add(group)
  scene.add(new T.HemisphereLight(0xfffdf7, 0xe2dfd8, 1.68))
  const sun = place(scene, new T.DirectionalLight(0xfff6e8, 2.16), -4, 7, 3)
  renderer.shadowMap.enabled = true
  sun.castShadow = true
  Object.assign(sun.shadow.camera, { left: -2.5, right: 2.5, top: 2.5, bottom: -2.5 })
  sun.shadow.normalBias = 0.023
  sun.shadow.bias = -0.0004
  place(scene, new T.DirectionalLight(0xfff7df, 1), 2, 3, -4)
  const objects = new Map()
  return {
    select(name) {
      if (!objects.has(name)) {
        const object = new T.Group()
        models[name](object)
        objects.set(name, object)
      }
      group.clear()
      group.add(objects.get(name))
      camera.position.set(0, { salad: 6.7, pancakes: 4.7, burger: 3.3, sushi: 5.7, apple: 3.6 }[name], 9)
      camera.lookAt(0, 0, 0)
    },
    draw(angle, tilt = 0) {
      group.rotation.y = angle
      group.rotation.x = tilt
      renderer.render(scene, camera)
    },
    resize(pixels) {
      renderer.setSize(pixels, pixels, false)
    },
  }
}
