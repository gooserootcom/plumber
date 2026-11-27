import { useLayoutEffect, useRef, useState } from 'react'
import type { GraphNode, Job } from '../api'
import { Icon, StatusIcon, cx, duration } from '../ui'
import { uiScale } from '../appearance'

interface Props {
  graph: GraphNode[]
  jobs?: Job[]
  active?: number | null
  onSelect?: (jobId: number) => void
}

interface Edge { d: string; done: boolean }

// Dag renders jobs in columns by dependency depth, with curved connectors measured from the DOM.
export function Dag({ graph, jobs, active, onSelect }: Props) {
  const wrap = useRef<HTMLDivElement>(null)
  const [edges, setEdges] = useState<Edge[]>([])
  const levels: GraphNode[][] = []
  graph.forEach((n) => { (levels[n.level] ||= []).push(n) })

  // Each graph node may map to several matrix job instances.
  const instances = (id: string) => (jobs || []).filter((j) => j.job_id === id)

  useLayoutEffect(() => {
    const el = wrap.current
    if (!el) return
    const measure = () => {
      const base = el.getBoundingClientRect()
      const z = uiScale() // rects are in zoomed px; SVG coordinates and scroll offsets are not
      const box = (id: string) => {
        const nodes = el.querySelectorAll<HTMLElement>(`[data-node="${CSS.escape(id)}"]`)
        if (!nodes.length) return null
        const first = nodes[0].getBoundingClientRect(), last = nodes[nodes.length - 1].getBoundingClientRect()
        return { l: (first.left - base.left) / z + el.scrollLeft, r: (first.right - base.left) / z + el.scrollLeft, y: ((first.top + last.bottom) / 2 - base.top) / z }
      }
      const out: Edge[] = []
      graph.forEach((n) => n.needs.forEach((need) => {
        const a = box(need), b = box(n.id)
        if (!a || !b) return
        const x1 = a.r, x2 = b.l, mid = (x1 + x2) / 2
        const done = instances(need).length > 0 && instances(need).every((j) => j.status === 'success')
        out.push({ d: `M${x1},${a.y} C${mid},${a.y} ${mid},${b.y} ${x2},${b.y}`, done })
      }))
      setEdges(out)
    }
    measure()
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    return () => ro.disconnect()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [graph, jobs])

  if (!graph.length) return null
  return (
    <div className="g-dag" ref={wrap}>
      <svg className="g-dag__lines" width="100%" height="100%">
        {edges.map((e, i) => <path key={i} d={e.d} className={cx(e.done && 'is-done')} />)}
      </svg>
      <div className="g-dag__cols">
        {levels.map((col, li) => (
          <div className="g-dag__col" key={li}>
            {(col || []).map((n) => {
              const inst = instances(n.id)
              if (!jobs) {
                return (
                  <div key={n.id} data-node={n.id} className="g-dag__node" style={{ cursor: 'default' }}>
                    <span className="gr-well gr-well--sm" style={{ width: 30, height: 30, borderRadius: 10 }}><Icon name={n.approval ? 'lock' : 'workflow'} sm /></span>
                    <div style={{ minWidth: 0 }}>
                      <b>{n.name}</b>
                      <small>{n.steps} step{n.steps === 1 ? '' : 's'}{n.matrix > 1 ? ` · ×${n.matrix}` : ''}{n.if ? ' · conditional' : ''}</small>
                    </div>
                  </div>
                )
              }
              return inst.map((j) => (
                <button key={j.id} data-node={n.id} className={cx('g-dag__node', active === j.id && 'is-active')} onClick={() => onSelect?.(j.id)}>
                  <StatusIcon status={j.status} />
                  <div style={{ minWidth: 0 }}>
                    <b title={j.name}>{j.name}</b>
                    <small>{j.status === 'waiting' ? 'needs approval' : j.status === 'skipped' ? 'skipped' : j.started_at ? duration(j.started_at, j.finished_at) : j.status}</small>
                  </div>
                </button>
              ))
            })}
          </div>
        ))}
      </div>
    </div>
  )
}
