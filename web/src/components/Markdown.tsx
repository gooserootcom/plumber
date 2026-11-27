// A small Markdown renderer for the in-app guide (docs/guide/*.md). It builds React
// elements directly (no innerHTML), and supports what the guide uses: headings with
// anchors, paragraphs, lists, fenced code, tables, block quotes, rules and inline
// code / bold / italics / links. Links to /docs/... stay inside the app.
import { Fragment, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { CodeBlock } from '../ui'

export function slugify(s: string): string {
  return s.toLowerCase().replace(/[`*_]/g, '').replace(/[^a-z0-9\s-]/g, '').trim().replace(/\s+/g, '-')
}

export interface Heading { level: number; text: string; id: string }

// headings lists the ## and ### headings of a document (for "On this page").
export function headings(md: string): Heading[] {
  const out: Heading[] = []
  let fence = false
  for (const line of md.split('\n')) {
    if (line.startsWith('```')) fence = !fence
    const m = !fence && /^(#{2,3})\s+(.*)$/.exec(line)
    if (m) out.push({ level: m[1].length, text: stripInline(m[2]), id: slugify(m[2]) })
  }
  return out
}

export function stripInline(s: string): string {
  return s.replace(/`([^`]+)`/g, '$1').replace(/\*\*([^*]+)\*\*/g, '$1').replace(/\*([^*]+)\*/g, '$1').replace(/\[([^\]]+)\]\([^)]+\)/g, '$1')
}

// ---- inline ----

const inlineRe = /(`[^`]+`)|(\*\*[^*]+\*\*)|(\*[^*\s][^*]*\*)|(\[[^\]]+\]\([^)\s]+\))/g

function inline(text: string, key = ''): ReactNode[] {
  const out: ReactNode[] = []
  let last = 0
  let i = 0
  for (const m of text.matchAll(inlineRe)) {
    const at = m.index ?? 0
    if (at > last) out.push(text.slice(last, at))
    const tok = m[0]
    const k = `${key}-${i++}`
    if (m[1]) out.push(<span key={k} className="gr-code">{tok.slice(1, -1)}</span>)
    else if (m[2]) out.push(<b key={k} style={{ display: 'inline' }}>{inline(tok.slice(2, -2), k)}</b>)
    else if (m[3]) out.push(<em key={k}>{inline(tok.slice(1, -1), k)}</em>)
    else {
      const lm = /^\[([^\]]+)\]\(([^)\s]+)\)$/.exec(tok)!
      const [label, href] = [lm[1], lm[2]]
      if (href.startsWith('/')) out.push(<Link key={k} className="g-link" to={href}>{inline(label, k)}</Link>)
      else if (href.startsWith('#')) out.push(<a key={k} className="g-link" href={href}>{inline(label, k)}</a>)
      else out.push(<a key={k} className="g-link" href={href} target="_blank" rel="noreferrer">{inline(label, k)}</a>)
    }
    last = at + tok.length
  }
  if (last < text.length) out.push(text.slice(last))
  return out
}

// ---- blocks ----

function splitRow(line: string): string[] {
  let s = line.trim()
  if (s.startsWith('|')) s = s.slice(1)
  if (s.endsWith('|')) s = s.slice(0, -1)
  // Split on pipes that are not inside `code`.
  const cells: string[] = []
  let cur = ''
  let code = false
  for (const ch of s) {
    if (ch === '`') code = !code
    if (ch === '|' && !code) { cells.push(cur.trim()); cur = ''; continue }
    cur += ch
  }
  cells.push(cur.trim())
  return cells
}

const isTableSep = (l: string) => /^\s*\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)*\|?\s*$/.test(l)
const listItem = /^(\s*)([-*]|\d+\.)\s+(.*)$/

export function Markdown({ source }: { source: string }) {
  const lines = source.replace(/\r\n/g, '\n').split('\n')
  const blocks: ReactNode[] = []
  let i = 0
  let n = 0
  const key = () => `b${n++}`

  while (i < lines.length) {
    const line = lines[i]
    if (!line.trim()) { i++; continue }

    if (line.startsWith('```')) {
      const body: string[] = []
      i++
      while (i < lines.length && !lines[i].startsWith('```')) body.push(lines[i++])
      i++
      blocks.push(<div key={key()} className="g-md__code"><CodeBlock>{body.join('\n')}</CodeBlock></div>)
      continue
    }

    const h = /^(#{2,4})\s+(.*)$/.exec(line)
    if (h) {
      const level = h[1].length
      const Tag = (`h${level}`) as 'h2' | 'h3' | 'h4'
      const id = slugify(h[2])
      blocks.push(<Tag key={key()} id={id} className={`g-md__h${level}`}>{inline(h[2])}<a className="g-md__anchor" href={`#${id}`} aria-label="Link to this section">#</a></Tag>)
      i++
      continue
    }

    if (/^(-{3,}|\*{3,})\s*$/.test(line)) { blocks.push(<hr key={key()} className="g-md__hr" />); i++; continue }

    if (line.trim().startsWith('|') && i + 1 < lines.length && isTableSep(lines[i + 1])) {
      const head = splitRow(line)
      const rows: string[][] = []
      i += 2
      while (i < lines.length && lines[i].trim().startsWith('|')) rows.push(splitRow(lines[i++]))
      blocks.push(
        <div key={key()} className="gr-tablewrap g-md__table"><table className="gr-table">
          <thead><tr>{head.map((c, k) => <th key={k}>{inline(c)}</th>)}</tr></thead>
          <tbody>{rows.map((r, ri) => <tr key={ri}>{r.map((c, k) => <td key={k}>{inline(c, `${ri}-${k}`)}</td>)}</tr>)}</tbody>
        </table></div>,
      )
      continue
    }

    if (line.startsWith('>')) {
      const body: string[] = []
      while (i < lines.length && lines[i].startsWith('>')) body.push(lines[i++].replace(/^>\s?/, ''))
      blocks.push(<blockquote key={key()} className="g-md__quote">{inline(body.join(' '))}</blockquote>)
      continue
    }

    const li = listItem.exec(line)
    if (li) {
      const ordered = /\d/.test(li[2])
      const items: string[] = []
      while (i < lines.length) {
        const m = listItem.exec(lines[i])
        if (m) { items.push(m[3]); i++; continue }
        // Indented continuation lines belong to the previous item.
        if (items.length && /^\s{2,}\S/.test(lines[i])) { items[items.length - 1] += ' ' + lines[i].trim(); i++; continue }
        break
      }
      const Tag = ordered ? 'ol' : 'ul'
      blocks.push(<Tag key={key()} className="g-md__list">{items.map((it, k) => <li key={k}>{inline(it, String(k))}</li>)}</Tag>)
      continue
    }

    const para: string[] = []
    while (i < lines.length && lines[i].trim() && !/^(#{2,4}\s|```|>|\s*([-*]|\d+\.)\s)/.test(lines[i]) &&
      !(lines[i].trim().startsWith('|') && i + 1 < lines.length && isTableSep(lines[i + 1]))) para.push(lines[i++].trim())
    blocks.push(<p key={key()} className="g-md__p">{inline(para.join(' '))}</p>)
  }
  return <div className="g-md">{blocks.map((b, k) => <Fragment key={k}>{b}</Fragment>)}</div>
}
