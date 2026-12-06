import { toBlob, toSvg } from 'html-to-image'

import type { TopologyResponse } from './types'

export type ExportFormat = 'png' | 'svg' | 'json' | 'drawio'

/** Margin around the map in an exported image. */
const PADDING = 48
/** Largest side of an exported image: big maps are scaled down to it. */
const MAX_SIDE = 8192

export interface Box {
  x: number
  y: number
  width: number
  height: number
}

/**
 * The boxes of the nodes as drawn, in map coordinates: each node element's
 * translate() and size (the list of nodes alone can disagree with what is on
 * screen, which cut exported maps).
 */
export function drawnBoxes(viewport: Element): Box[] {
  const out: Box[] = []
  for (const el of viewport.querySelectorAll<HTMLElement>('.vue-flow__node')) {
    const m = /translate\(\s*(-?[\d.]+)px\s*,\s*(-?[\d.]+)px\s*\)/.exec(el.style.transform)
    if (!m || el.style.display === 'none' || el.style.visibility === 'hidden') continue
    out.push({ x: Number(m[1]), y: Number(m[2]), width: el.offsetWidth, height: el.offsetHeight })
  }
  return out
}

/**
 * Size and transform that fit every box in an image (the whole map, not just
 * what is on screen), at 1:1 when it fits within MAX_SIDE.
 */
export function exportFrame(boxes: Box[]): {
  width: number
  height: number
  transform: string
} {
  const rect = boxes.length
    ? (() => {
        const x = Math.min(...boxes.map((b) => b.x))
        const y = Math.min(...boxes.map((b) => b.y))
        const right = Math.max(...boxes.map((b) => b.x + b.width))
        const bottom = Math.max(...boxes.map((b) => b.y + b.height))
        return { x, y, width: right - x, height: bottom - y }
      })()
    : { x: 0, y: 0, width: 1, height: 1 }
  const scale = Math.min(
    1,
    MAX_SIDE / Math.max(rect.width + 2 * PADDING, rect.height + 2 * PADDING, 1),
  )
  const width = Math.ceil((rect.width + 2 * PADDING) * scale)
  const height = Math.ceil((rect.height + 2 * PADDING) * scale)
  const x = (PADDING - rect.x) * scale
  const y = (PADDING - rect.y) * scale
  return { width, height, transform: `translate(${x}px, ${y}px) scale(${scale})` }
}

/** SVG properties that come from style sheets: copied inline while exporting,
 * since an exported SVG does not carry the page's CSS (a wire's path would be
 * filled black, drawing triangles). */
const SVG_STYLE = [
  'fill',
  'stroke',
  'stroke-width',
  'stroke-dasharray',
  'stroke-linecap',
  'opacity',
]

/** Inlines the computed SVG styles under `root`; returns a function that undoes it. */
export function inlineSvgStyles(root: Element): () => void {
  const saved: [SVGElement, string | null][] = []
  for (const el of root.querySelectorAll<SVGElement>('svg *')) {
    saved.push([el, el.getAttribute('style')])
    const computed = getComputedStyle(el)
    for (const prop of SVG_STYLE) {
      const value = computed.getPropertyValue(prop)
      if (value) el.style.setProperty(prop, value)
    }
  }
  return () => {
    for (const [el, style] of saved) {
      if (style === null) el.removeAttribute('style')
      else el.setAttribute('style', style)
    }
  }
}

/** The map as an image file: `viewport` is Vue Flow's viewport element. */
export async function mapImage(
  format: 'png' | 'svg',
  viewport: HTMLElement,
  background: string,
): Promise<Blob> {
  const { width, height, transform } = exportFrame(drawnBoxes(viewport))
  const options = {
    backgroundColor: background,
    width,
    height,
    pixelRatio: format === 'png' ? 2 : 1, // sharp on high-density screens
    style: { width: `${width}px`, height: `${height}px` },
  }
  // The screen's pan and zoom live on the pane inside the viewport: it gets
  // the export's framing while the image is taken (else the map came out
  // shifted by the current pan, and cut).
  const pane = viewport.querySelector<HTMLElement>('.vue-flow__transformationpane') ?? viewport
  const paneTransform = pane.style.transform
  pane.style.transform = transform
  const restore = inlineSvgStyles(viewport)
  try {
    if (format === 'svg') return dataURLBlob(await toSvg(viewport, options))
    const png = await toBlob(viewport, options)
    if (!png) throw new Error('the map could not be drawn')
    return png
  } finally {
    restore()
    pane.style.transform = paneTransform
  }
}

/**
 * A data URL's content as a Blob. The file is handed to the browser as a Blob
 * URL: a big map's SVG is a data URL of many megabytes, longer than browsers
 * accept as a link (Chrome drops it without a word).
 */
export function dataURLBlob(url: string): Blob {
  const comma = url.indexOf(',')
  const head = url.slice(5, comma) // after "data:"
  const body = url.slice(comma + 1)
  const type = head.split(';')[0] || 'application/octet-stream'
  if (head.endsWith(';base64')) {
    const bytes = Uint8Array.from(atob(body), (c) => c.charCodeAt(0))
    return new Blob([bytes], { type })
  }
  return new Blob([decodeURIComponent(body)], { type })
}

/** The topology as JSON: nodes, links, areas and layout, as the API gives them. */
export function mapJSON(data: TopologyResponse): string {
  const { topology, areas, layout, generated_at } = data
  return JSON.stringify({ generated_at, topology, areas, layout }, null, 2)
}

/** "omini-map-2026-10-07.png" */
export function exportName(format: ExportFormat, now = new Date()): string {
  return `omini-map-${now.toISOString().slice(0, 10)}.${format}`
}

/** How long a download's Blob URL is kept: the browser reads it after the click. */
const REVOKE_AFTER_MS = 60_000

/** Saves a file (a Blob, or text of the given type). */
export function download(content: Blob | string, filename: string, type = 'application/json') {
  const blob = typeof content === 'string' ? new Blob([content], { type }) : content
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  document.body.appendChild(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), REVOKE_AFTER_MS)
}
