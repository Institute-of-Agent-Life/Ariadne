import { useEffect, useLayoutEffect, useRef, useState, type RefObject } from 'react'
import { flushSync } from 'react-dom'
import type { Cell } from './treeGraph'

export const pitch = { x: 204, y: 140 }
// Wide enough to bring any node to the middle of the largest window.
export const pad = { x: Math.max(340, screen.width / 2), y: Math.max(220, screen.height / 2) }
const bar = 56 // the zoom buttons lie over the lower edge

// Lives as long as the window, so that leaving the tree loses neither the
// view nor the place of any node.
export interface Camera { cells: Map<string, Cell>; zoom: number; left: number; top: number; moved: boolean }
export const newCamera = (): Camera => ({ cells: new Map(), zoom: 0, left: 0, top: 0, moved: false })

const clamp = (value: number, low: number, high: number) => Math.min(high, Math.max(low, value))
type Box = { x: number; y: number; w: number; h: number }

// The field is an ordinary scroll container, so focus and scrollIntoView find
// every node. Dragging scrolls it and zooming only scales what is inside.
export function useField(camera: RefObject<Camera>, size: { x: number; y: number }, edge: { col: number; row: number }) {
  const view = useRef<HTMLDivElement>(null)
  const [zoom, setZoom] = useState(camera.current.zoom || 1)
  const drag = useRef<{ x: number; y: number }>(undefined)

  // Keep the point of the world that is under x, y where it is.
  function scale(next: number, x = (view.current?.clientWidth ?? 0) / 2, y = (view.current?.clientHeight ?? 0) / 2) {
    const box = view.current
    if (!box) return
    camera.current.moved = true
    const old = camera.current.zoom || zoom
    next = clamp(next, .3, 1.8)
    const left = (box.scrollLeft + x - pad.x) / old, top = (box.scrollTop + y - pad.y) / old
    camera.current.zoom = next
    flushSync(() => setZoom(next))
    box.scrollLeft = pad.x + left * next - x
    box.scrollTop = pad.y + top * next - y
  }
  function look(x: number, y: number, behavior: ScrollBehavior = 'auto') {
    const box = view.current
    const still = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches
    box?.scrollTo?.({ left: pad.x + x * camera.current.zoom - box.clientWidth / 2, top: pad.y + y * camera.current.zoom - box.clientHeight / 2,
      behavior: still ? 'auto' : behavior })
  }
  // The scroll range follows the zoom, so look only once that is on the page.
  const aim = useRef<{ x: number; y: number }>(undefined)
  function settle() {
    if (aim.current) look(aim.current.x, aim.current.y)
    aim.current = undefined
  }
  useLayoutEffect(settle, [zoom])

  const wheel = useRef(scale)
  wheel.current = scale
  useEffect(() => {
    const box = view.current!
    // React listens passively and could not keep the page still.
    function turn(event: WheelEvent) {
      if (event.shiftKey || Math.abs(event.deltaX) > Math.abs(event.deltaY)) return
      event.preventDefault()
      const area = box.getBoundingClientRect()
      wheel.current((camera.current.zoom || 1) * Math.exp(-event.deltaY * (event.ctrlKey ? .01 : .0018)), event.clientX - area.left, event.clientY - area.top)
    }
    box.addEventListener('wheel', turn, { passive: false })
    return () => box.removeEventListener('wheel', turn)
  }, [])

  // Growing upwards or to the left moves the origin, but not what is on screen.
  const origin = useRef(edge)
  useLayoutEffect(() => {
    const box = view.current!
    box.scrollLeft += (origin.current.col - edge.col) * pitch.x * zoom
    box.scrollTop += (origin.current.row - edge.row) * pitch.y * zoom
    origin.current = edge
  }, [edge.col, edge.row])

  const room = (area: HTMLElement, box: Box) =>
    Math.min((area.clientWidth || 1) / (box.w + 40), ((area.clientHeight || 1) - bar) / (box.h + 10))

  return {
    view, zoom, scale,
    holds: (box: Box, least: number) => !!view.current && room(view.current, box) >= least,
    center: (point: { x: number; y: number }) => look(point.x, point.y + 30, 'smooth'),
    fit(box: Box, least: number, y = box.y + box.h / 2) {
      const area = view.current
      if (!area) return
      const next = clamp(room(area, box), least, 1.15)
      camera.current.zoom = next
      // What does not fit starts at its left edge, where the study is.
      const wide = (area.clientWidth || 1) / next
      aim.current = { x: box.w > wide ? box.x + wide / 2 : box.x + box.w / 2, y: box.h * next > area.clientHeight - bar ? y : box.y + (box.h + bar / next) / 2 }
      setZoom(next)
      if (next === zoom) settle()
    },
    restore() {
      view.current!.scrollLeft = camera.current.left
      view.current!.scrollTop = camera.current.top
    },
    remember() {
      camera.current.left = view.current!.scrollLeft
      camera.current.top = view.current!.scrollTop
    },
    drag: {
      onPointerDown(event: React.PointerEvent<HTMLDivElement>) {
        if (event.button || (event.target as HTMLElement).closest('button')) return
        drag.current = { x: event.clientX, y: event.clientY }
        camera.current.moved = true
        event.currentTarget.setPointerCapture?.(event.pointerId)
      },
      onPointerMove(event: React.PointerEvent<HTMLDivElement>) {
        if (!drag.current) return
        event.currentTarget.scrollLeft -= event.clientX - drag.current.x
        event.currentTarget.scrollTop -= event.clientY - drag.current.y
        drag.current = { x: event.clientX, y: event.clientY }
      },
      onPointerUp() { drag.current = undefined },
      onPointerCancel() { drag.current = undefined }
    }
  }
}
