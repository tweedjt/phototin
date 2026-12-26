// Draws the cards of a yearly recap. Every card is one picture, so what is shared is what was on the screen.
// Each takes a moment from 0 to 1, to come in gently, and is finished at 1.

export const width = 1080
export const height = 1920

const gold = '#dcb76f', cream = '#fbf4e2', ink = '#1a2b4a'
const tins = {
  blue: ['#16356a', '#2a549c', '#1d437f'],
  red: ['#6d1420', '#a5283a', '#871d2d'],
  green: ['#0f4035', '#1f6b58', '#165246'],
  plum: ['#3d1f55', '#69408c', '#50296f'],
  night: ['#070d1a', '#14264a', '#0c172c'],
}
const serif = 'ui-serif, "New York", Georgia, serif'
const sans = 'ui-rounded, system-ui, -apple-system, sans-serif'
const monthNames = Array.from({ length: 12 }, (_, month) => new Date(2024, month, 1).toLocaleDateString(undefined, { month: 'long' }))

const number = value => Math.round(value).toLocaleString()
const clamp = value => Math.max(0, Math.min(1, value))
const ease = value => 1 - (1 - clamp(value)) ** 3
// The part of the moment that belongs to one thing, when several follow each other.
const phase = (moment, start, length = 0.45) => ease((moment - start) / length)

export function cardsFor(recap, pictures) {
  const cards = [cover, count, months, busiest, places, farthest, people, highlights, summary]
  return cards.map(card => card(recap, pictures)).filter(Boolean)
}

// Which pictures the cards need.
export function picturesOf({ highlights, busiestDay, farthest, people }) {
  const photos = [...new Set([...highlights, ...busiestDay.photos, farthest?.photo].filter(Boolean))]
  return { photos, faces: people.map(({ id }) => id) }
}

function cover({ year, highlights }, { photos }) {
  return {
    name: 'cover',
    draw(c, moment) {
      tin(c, 'blue')
      const prints = highlights.slice(-5).map(id => photos[id]).filter(Boolean)
      const spots = [[250, 650, -15], [830, 640, 14], [390, 470, -6], [690, 450, 8], [540, 680, 1]]
      prints.forEach((image, index) => {
        const [x, y, turn] = spots[index]
        const landed = phase(moment, index * 0.09)
        print(c, image, x, y - (1 - landed) * 1100, 400, turn * (3 - 2 * landed))
      })
      front(c, 'blue', 1010)
      label(c, 'PhotoTin', width / 2, 1240, 60)
      words(c, 'Your', width / 2, 1440, 84, { font: serif, color: gold, alpha: phase(moment, 0.45) })
      words(c, year, width / 2, 1670, 270, { font: serif, weight: 700, alpha: phase(moment, 0.5) })
    },
  }
}

function count({ photos, videos, seconds, days }, { photos: images }) {
  const minutes = Math.round(seconds / 60)
  return {
    name: 'photos',
    draw(c, moment) {
      tin(c, 'red')
      scatter(c, Object.values(images), moment)
      heading(c, 'You kept', moment, 620)
      words(c, number(photos * phase(moment, 0.1, 0.8)), width / 2, 930, fit(c, number(photos), 330, 900, serif), { font: serif, weight: 700, color: gold })
      words(c, photos === 1 ? 'photo' : 'photos', width / 2, 1060, 84, { font: serif })
      const extra = [
        videos && `and ${number(videos)} ${videos === 1 ? 'video' : 'videos'}${minutes ? `, ${number(minutes)} ${minutes === 1 ? 'minute' : 'minutes'} long` : ''}`,
        `on ${number(days)} ${days === 1 ? 'day' : 'days'} of the year`,
      ].filter(Boolean)
      extra.forEach((text, index) => words(c, text, width / 2, 1230 + index * 84, 52, { alpha: phase(moment, 0.5 + index * 0.1), most: 960 }))
      brand(c)
    },
  }
}

function months({ months, year }) {
  const most = Math.max(...months), best = months.indexOf(most)
  if (months.filter(Boolean).length < 2) return null
  return {
    name: 'months',
    draw(c, moment) {
      tin(c, 'green')
      heading(c, 'Your month was', moment, 330)
      words(c, monthNames[best], width / 2, 530, fit(c, monthNames[best], 200, 900, serif), { font: serif, weight: 700, color: gold, alpha: phase(moment, 0.1) })
      words(c, `${number(most)} photos and videos`, width / 2, 640, 52, { alpha: phase(moment, 0.2) })
      const bottom = 1560, tallest = 720, step = 78, left = (width - step * 12) / 2
      months.forEach((amount, month) => {
        const tall = Math.max(8, amount / most * tallest * phase(moment, 0.15 + month * 0.03, 0.5)), x = left + month * step
        c.fillStyle = month === best ? gold : 'rgb(251 244 226 / .32)'
        rounded(c, x + 9, bottom - tall, step - 18, tall, 14)
        c.fill()
        words(c, monthNames[month].slice(0, 1).toUpperCase(), x + step / 2, bottom + 66, 40, { color: month === best ? gold : cream })
      })
      brand(c, year)
    },
  }
}

function busiest({ busiestDay }, { photos }) {
  const { day, count: amount, photos: ids } = busiestDay
  const images = ids.map(id => photos[id]).filter(Boolean)
  if (amount < 5) return null
  const date = new Date(`${day}T12:00`)
  const weekday = date.toLocaleDateString(undefined, { weekday: 'long' }), text = date.toLocaleDateString(undefined, { month: 'long', day: 'numeric' })
  return {
    name: 'day',
    draw(c, moment) {
      tin(c, 'plum')
      heading(c, `One ${weekday} to remember`, moment, 300)
      words(c, text, width / 2, 490, fit(c, text, 170, 940, serif), { font: serif, weight: 700, color: gold, alpha: phase(moment, 0.1) })
      const spots = images.length === 1 ? [[540, 980, -3, 680]] : images.length === 2 ? [[360, 860, -8, 520], [720, 1120, 7, 520]] : [[320, 830, -9, 470], [770, 900, 8, 470], [520, 1210, -2, 500]]
      images.forEach((image, index) => {
        const [x, y, turn, size] = spots[index], landed = phase(moment, 0.2 + index * 0.13)
        print(c, image, x, y + (1 - landed) * 900, size, turn * landed)
      })
      const isBare = images.length === 0
      words(c, number(amount), width / 2, isBare ? 1050 : 1640, isBare ? 360 : 130, { font: serif, weight: 700, alpha: phase(moment, 0.6) })
      words(c, 'photos and videos in one day', width / 2, isBare ? 1180 : 1715, 50, { alpha: phase(moment, 0.65) })
      brand(c)
    },
  }
}

function places({ places, placeCount, countries }) {
  if (placeCount < 2) return null
  return {
    name: 'places',
    draw(c, moment) {
      tin(c, 'blue')
      heading(c, 'You took photos in', moment, 330)
      words(c, `${number(placeCount)} places`, width / 2, 530, fit(c, `${number(placeCount)} places`, 190, 920, serif), { font: serif, weight: 700, color: gold, alpha: phase(moment, 0.1) })
      if (countries > 1) words(c, `in ${number(countries)} countries`, width / 2, 640, 56, { alpha: phase(moment, 0.2) })
      places.forEach(({ name, count: amount }, index) => {
        const alpha = phase(moment, 0.25 + index * 0.1), y = 820 + index * 170
        c.save()
        c.globalAlpha = alpha
        c.translate((1 - alpha) * 120, 0)
        c.fillStyle = 'rgb(251 244 226 / .12)'
        rounded(c, 90, y - 76, 900, 142, 34)
        c.fill()
        words(c, String(index + 1), 160, y + 18, 62, { font: serif, weight: 700, color: gold })
        words(c, name, 230, y + 17, fit(c, name, 54, 540, sans, 600), { align: 'left', weight: 600 })
        words(c, number(amount), 945, y + 16, 44, { align: 'right', color: 'rgb(251 244 226 / .8)' })
        c.restore()
      })
      brand(c)
    },
  }
}

function farthest({ farthest }, { photos }) {
  if (!farthest) return null
  const inMiles = /-(US|GB|LR|MM)\b/.test(navigator.language)
  const distance = inMiles ? farthest.kilometers * 0.621371 : farthest.kilometers
  const [town, ...rest] = farthest.place.split(', ')
  return {
    name: 'farthest',
    draw(c, moment) {
      const image = photos[farthest.photo]
      tin(c, 'night')
      if (image) print(c, image, width / 2, 760 + (1 - phase(moment, 0.05)) * 700, 780, -3 * phase(moment, 0.05))
      heading(c, 'Your farthest trip', moment, 250)
      const top = image ? 1380 : 860
      words(c, town, width / 2, top, fit(c, town, 160, 940, serif), { font: serif, weight: 700, color: gold, alpha: phase(moment, 0.3) })
      words(c, rest.at(-1) ?? '', width / 2, top + 90, 54, { alpha: phase(moment, 0.4), most: 900 })
      words(c, `${number(distance * phase(moment, 0.3, 0.7))} ${inMiles ? 'miles' : 'km'} from home`, width / 2, top + 220, 64, { font: serif, alpha: phase(moment, 0.45) })
      brand(c)
    },
  }
}

function people({ people }, { faces }) {
  const known = people.filter(({ id }) => faces[id])
  if (!known.length) return null
  const spots = [[[540, 960, 300]], [[330, 900, 215], [750, 1080, 215]], [[540, 790, 215], [300, 1240, 175], [780, 1240, 175]], [[320, 690, 185], [760, 690, 185], [320, 1260, 185], [760, 1260, 185]]][known.length - 1]
  return {
    name: 'people',
    draw(c, moment) {
      tin(c, 'red')
      heading(c, known.length === 1 ? 'The face of your year' : 'The faces of your year', moment, 330)
      known.forEach(({ id, name, count: amount }, index) => {
        const [x, y, size] = spots[index], alpha = phase(moment, 0.15 + index * 0.12), radius = size * (0.7 + 0.3 * alpha)
        c.save()
        c.globalAlpha = alpha
        circle(c, x, y, radius + 16, gold)
        c.beginPath()
        c.arc(x, y, radius, 0, Math.PI * 2)
        c.clip()
        filled(c, faces[id], x - radius, y - radius, radius * 2, radius * 2)
        c.restore()
        words(c, name, x, y + size + 82, fit(c, name, 60, size * 2.2, serif, 700), { font: serif, weight: 700, alpha })
        words(c, `${number(amount)} photos`, x, y + size + 136, 38, { alpha: alpha * 0.85 })
      })
      brand(c)
    },
  }
}

function highlights({ highlights, year }, { photos }) {
  const images = highlights.map(id => photos[id]).filter(Boolean).slice(0, 9)
  if (images.length < 4) return null
  const columns = images.length < 9 ? 2 : 3, shown = columns === 3 ? images : images.slice(0, images.length < 6 ? 4 : 6), rows = shown.length / columns
  return {
    name: 'highlights',
    draw(c, moment) {
      tin(c, 'night')
      heading(c, `${year} in ${shown.length} photos`, moment, 270)
      const gap = 20, wide = (width - 120 - gap * (columns - 1)) / columns, tall = Math.min(wide * 1.32, (1360 - gap * (rows - 1)) / rows)
      shown.forEach((image, index) => {
        const alpha = phase(moment, 0.1 + index * 0.06), x = 60 + index % columns * (wide + gap), y = 360 + Math.floor(index / columns) * (tall + gap)
        c.save()
        c.globalAlpha = alpha
        rounded(c, x, y + (1 - alpha) * 80, wide, tall, 22)
        c.clip()
        c.drawImage(once(`${image.src} cell ${wide}`, wide, tall, cell => filled(cell, image, 0, 0, wide, tall)), x, y + (1 - alpha) * 80)
        c.restore()
      })
      brand(c)
    },
  }
}

function summary(recap, { photos }) {
  const { year, name, photos: amount, videos, places, placeCount, months, people, highlights, farthest } = recap
  const lines = [
    [number(amount), amount === 1 ? 'photo' : 'photos'],
    videos && [number(videos), videos === 1 ? 'video' : 'videos'],
    placeCount > 1 && [number(placeCount), 'places'],
    [monthNames[months.indexOf(Math.max(...months))], 'top month'],
    places[0] && placeCount > 1 && [farthest ? farthest.place.split(', ')[0] : places[0].name, farthest ? 'farthest trip' : 'top place'],
    people[0] && [people[0].name, 'top person'],
  ].filter(Boolean).slice(0, 6)
  return {
    name: 'summary',
    draw(c, moment) {
      tin(c, 'blue')
      const prints = highlights.slice(-3).map(id => photos[id]).filter(Boolean)
      const spots = prints.length === 3 ? [[260, 560, -10], [820, 560, 10], [540, 500, 0]] : [[340, 540, -7], [740, 540, 7]]
      prints.forEach((image, index) => print(c, image, spots[index][0], spots[index][1] - (1 - phase(moment, index * 0.08)) * 900, 440, spots[index][2]))
      front(c, 'blue', 800)
      label(c, `${name}’s ${year}`, width / 2, 1010, 72)
      lines.forEach(([value, what], index) => {
        const x = index % 2 ? 790 : 290, y = 1270 + Math.floor(index / 2) * 180, alpha = phase(moment, 0.3 + index * 0.07)
        words(c, value, x, y, fit(c, value, 84, 440, serif, 700), { font: serif, weight: 700, color: gold, alpha })
        words(c, what, x, y + 54, 38, { alpha: alpha * 0.9 })
      })
      brand(c)
    },
  }
}

// Things that look the same in every frame are drawn once, and then only copied.
const drawn = new Map()

function once(key, wide, tall, draw) {
  if (!drawn.has(key)) {
    const canvas = document.createElement('canvas')
    canvas.width = wide
    canvas.height = tall
    draw(canvas.getContext('2d'))
    drawn.set(key, canvas)
  }
  return drawn.get(key)
}

export const forgetDrawings = () => drawn.clear()

// The side of a biscuit tin, with its snowflakes.
function tin(c, color) {
  c.drawImage(once(color, width, height, metal => {
    const [dark, light, middle] = tins[color]
    const shine = metal.createLinearGradient(0, 0, width, 0)
    for (const [at, shade] of [[0, dark], [0.28, middle], [0.5, light], [0.72, middle], [1, dark]]) shine.addColorStop(at, shade)
    metal.fillStyle = shine
    metal.fillRect(0, 0, width, height)
    snow(metal)
  }), 0, 0)
}

function snow(c) {
  c.strokeStyle = 'rgb(232 201 135 / .13)'
  c.lineWidth = 4
  c.lineCap = 'round'
  for (let row = 0; row * 180 < height + 180; row++) {
    for (let column = 0; column < 7; column++) flake(c, column * 180 + (row % 2) * 90, row * 180 + 40, 38)
  }
}

function flake(c, x, y, size) {
  c.beginPath()
  for (let arm = 0; arm < 6; arm++) {
    const angle = arm * Math.PI / 3 + Math.PI / 6
    const at = (share, turn = 0) => [x + Math.cos(angle + turn) * size * share, y + Math.sin(angle + turn) * size * share]
    c.moveTo(x, y)
    c.lineTo(...at(1))
    c.moveTo(...at(0.9, 0.32))
    c.lineTo(...at(0.62))
    c.lineTo(...at(0.9, -0.32))
  }
  c.stroke()
}

// Covers the lower part, so that prints seem to stick out of an open tin.
function front(c, color, top) {
  c.save()
  c.beginPath()
  c.ellipse(width / 2, top, width / 2 + 60, 110, 0, Math.PI, 0, true)
  c.lineTo(width + 60, height)
  c.lineTo(-60, height)
  c.closePath()
  c.clip()
  tin(c, color)
  c.restore()
  c.strokeStyle = gold
  c.lineWidth = 14
  c.beginPath()
  c.ellipse(width / 2, top, width / 2 + 60, 110, 0, Math.PI, 0, true)
  c.stroke()
}

function label(c, text, x, y, size) {
  const small = fit(c, text, size, 720, serif, 700)
  c.font = `700 ${small}px ${serif}`
  const wide = c.measureText(text).width / 2 + small * 1.35, tall = small * 1.05
  c.fillStyle = cream
  c.beginPath()
  c.ellipse(x, y, wide, tall, 0, 0, Math.PI * 2)
  c.fill()
  c.strokeStyle = gold
  c.lineWidth = 5
  c.beginPath()
  c.ellipse(x, y, wide - 14, tall - 14, 0, 0, Math.PI * 2)
  c.stroke()
  words(c, text, x, y + small * 0.34, small, { font: serif, weight: 700, color: ink })
}

function print(c, image, x, y, wide, turn) {
  const tall = wide * 1.12, room = 70 // for the shadow
  const picture = once(`${image.src} ${wide}`, wide + room * 2, tall + room * 2, paper => {
    const edge = wide * 0.055, foot = wide * 0.17
    paper.shadowColor = 'rgb(0 0 0 / .45)'
    paper.shadowBlur = 44
    paper.shadowOffsetY = 18
    paper.fillStyle = '#fff'
    paper.fillRect(room, room, wide, tall)
    paper.shadowColor = 'transparent'
    filled(paper, image, room + edge, room + edge, wide - edge * 2, tall - edge - foot)
  })
  c.save()
  c.translate(x, y)
  c.rotate(turn * Math.PI / 180)
  c.drawImage(picture, -wide / 2 - room, -tall / 2 - room)
  c.restore()
}

// Small prints in the corners, behind the words.
function scatter(c, images, moment) {
  const spots = [[150, 260, -14], [900, 230, 11], [140, 1640, 9], [930, 1610, -10]]
  images.slice(0, 4).forEach((image, index) => {
    const [x, y, turn] = spots[index], landed = phase(moment, index * 0.08)
    c.save()
    c.globalAlpha = landed
    print(c, image, x, y + (1 - landed) * 160, 330, turn)
    c.restore()
  })
}

// Fills an area with the middle of a picture. Faces are more often in the upper half.
function filled(c, image, x, y, wide, tall) {
  const scale = Math.max(wide / image.naturalWidth, tall / image.naturalHeight)
  const w = wide / scale, h = tall / scale
  c.drawImage(image, (image.naturalWidth - w) / 2, (image.naturalHeight - h) * 0.4, w, h, x, y, wide, tall)
}

function heading(c, text, moment, y) {
  words(c, text, width / 2, y, fit(c, text, 68, 940, serif), { font: serif, alpha: phase(moment, 0) })
}

function brand(c) {
  words(c, 'PhotoTin', width / 2, height - 70, 40, { font: serif, weight: 700, color: 'rgb(220 183 111 / .9)' })
}

function words(c, text, x, y, size, { font = sans, weight = 400, color = cream, align = 'center', alpha = 1, most } = {}) {
  if (c.globalAlpha * alpha < 0.01) return // Safari keeps text invisible that was drawn so once
  c.save()
  c.globalAlpha *= alpha
  c.fillStyle = color
  c.textAlign = align
  c.font = `${weight} ${most ? fit(c, text, size, most, font, weight) : size}px ${font}`
  c.fillText(text, x, y)
  c.restore()
}

// The largest size at which a text still fits.
function fit(c, text, size, most, font, weight = 700) {
  c.font = `${weight} ${size}px ${font}`
  return Math.min(size, size * most / c.measureText(text).width)
}

function rounded(c, x, y, wide, tall, radius) {
  c.beginPath()
  c.roundRect(x, y, wide, tall, Math.min(radius, tall / 2))
}

function circle(c, x, y, radius, color) {
  c.beginPath()
  c.arc(x, y, radius, 0, Math.PI * 2)
  c.fillStyle = color
  c.fill()
}
