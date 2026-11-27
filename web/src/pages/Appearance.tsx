import React, { useEffect, useState } from 'react'
import { PageHead } from '../App'
import { ACCENTS, DEFAULTS, SCALES, fmtAbsolute, resetAppearance, resolvedTheme, setAppearance, useAppearance, useSyncState, type Appearance as Prefs } from '../appearance'
import { ansiToNodes } from '../components/LogViewer'
import { Badge, Button, Card, CodeBlock, Confirm, Icon, Input, Seg, StatusBadge, Switch, ago, cx, useToast } from '../ui'

const SECTIONS = [
  { id: 'theme', label: 'Theme' },
  { id: 'color', label: 'Colour' },
  { id: 'layout', label: 'Text & layout' },
  { id: 'access', label: 'Accessibility' },
  { id: 'logs', label: 'Logs & code' },
  { id: 'time', label: 'Date & time' },
]

export default function Appearance() {
  const a = useAppearance()
  const [confirmReset, setConfirmReset] = useState(false)
  const toast = useToast()
  const changed = (Object.keys(DEFAULTS) as (keyof Prefs)[]).filter((k) => a[k] !== DEFAULTS[k]).length
  const osReduced = useMedia('(prefers-reduced-motion: reduce)')
  const osDark = useMedia('(prefers-color-scheme: dark)')

  return (
    <>
      <PageHead overline="Preferences" title="Appearance" subtitle="Personalise how Plumber looks and reads for you. Changes apply instantly and only affect your account."
        actions={<>
          <SyncStatus />
          <Button variant="soft" pill icon="refresh" disabled={!changed} onClick={() => setConfirmReset(true)}>Reset to defaults</Button>
        </>} />

      <nav className="g-ap__nav" aria-label="Appearance sections">
        {SECTIONS.map((s) => <a key={s.id} href={`#${s.id}`} onClick={(e) => { e.preventDefault(); document.getElementById(s.id)?.scrollIntoView({ behavior: a.motion === 'reduce' ? 'auto' : 'smooth', block: 'start' }) }}>{s.label}</a>)}
      </nav>

      <div className="g-ap">
        <div className="gr-stack" style={{ gap: 20 }}>
          <Card id="theme" title="Theme" className="g-ap-section">
            <div className="g-ap-themes" role="radiogroup" aria-label="Colour theme">
              <ThemeChoice value="light" label="Light" current={a.theme}><Mini /></ThemeChoice>
              <ThemeChoice value="dark" label="Dark" current={a.theme}><Mini dark /></ThemeChoice>
              <ThemeChoice value="system" label="System" note={osDark ? 'now dark' : 'now light'} current={a.theme}>
                <div className="g-mini g-mini--split"><Mini /><Mini dark /></div>
              </ThemeChoice>
            </div>
            <p className="gr-caption" style={{ marginTop: 12 }}>System follows your operating system and switches automatically when it does.</p>
          </Card>

          <Card id="color" title="Colour" className="g-ap-section">
            <Row label="Accent colour" help="Used for the sidebar, primary buttons, links and highlights. Status colours (success, failure) never change.">
              <div className="g-ap-swatches" role="radiogroup" aria-label="Accent colour">
                {ACCENTS.map((c) => (
                  <button key={c.id} type="button" role="radio" aria-checked={a.accent === c.id} className="g-ap-swatch" onClick={() => setAppearance({ accent: c.id })}>
                    <span style={{ background: `linear-gradient(135deg, ${c.swatch[0]}, ${c.swatch[1]})` }}>{a.accent === c.id && <Icon name="check" />}</span>
                    {c.label}
                  </button>
                ))}
              </div>
            </Row>
          </Card>

          <Card id="layout" title="Text & layout" className="g-ap-section">
            <Row label="Interface size" help="Scales text, controls and spacing together. Your browser's zoom still works on top of this.">
              <Seg value={String(a.scale)} onChange={(v) => setAppearance({ scale: Number(v) })}
                options={SCALES.map((s) => ({ value: String(s), label: s === 1 ? '100% (default)' : `${Math.round(s * 100)}%` }))} />
            </Row>
            <Row label="Density" help="Compact fits more rows on screen: tighter cards, tables, buttons and log lines.">
              <div className="g-ap-density" role="radiogroup" aria-label="Density">
                {(['comfortable', 'compact'] as const).map((d) => (
                  <button key={d} type="button" role="radio" aria-checked={a.density === d} className="g-ap-choice" onClick={() => setAppearance({ density: d })}>
                    <div className={cx('g-ap-lines', d === 'compact' && 'g-ap-lines--compact')}>{Array.from({ length: d === 'compact' ? 6 : 4 }, (_, i) => <i key={i} />)}</div>
                    <div className="g-ap-choice__foot"><span className="g-ap-radio" />{d === 'compact' ? 'Compact' : 'Comfortable'}</div>
                  </button>
                ))}
              </div>
            </Row>
            <Row label="Corner style" help="Roundness of cards, buttons, inputs and dialogs.">
              <Seg value={a.radius} onChange={(v) => setAppearance({ radius: v })} options={[
                { value: 'rounded', label: 'Rounded' }, { value: 'subtle', label: 'Subtle' }, { value: 'square', label: 'Square' },
              ]} />
            </Row>
            <Row label="Interface font" help={<>Poppins is the Gooseroot brand typeface. System uses your OS font ({navigator.platform.toLowerCase().includes('mac') ? 'SF Pro' : 'Segoe UI / Roboto'}).</>}>
              <Seg value={a.font} onChange={(v) => setAppearance({ font: v })} options={[
                { value: 'brand', label: <span style={{ fontFamily: 'Poppins, sans-serif' }}>Poppins</span> },
                { value: 'system', label: <span style={{ fontFamily: '-apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif' }}>System</span> },
              ]} />
            </Row>
            <Row label="Sidebar" help="Auto shows labels on wide screens and switches to icons below 1100px. Phones always use the top menu.">
              <Seg value={a.sidebar} onChange={(v) => setAppearance({ sidebar: v })} options={[
                { value: 'auto', label: 'Auto' }, { value: 'expanded', label: 'Always labelled' }, { value: 'collapsed', label: 'Icons only' },
              ]} />
            </Row>
          </Card>

          <Card id="access" title="Accessibility" className="g-ap-section">
            <Row label="Reduce motion" help={<>Turns off transitions, hover lifts and animated loaders. {osReduced ? <b>Your system already asks for reduced motion.</b> : 'Your system is not asking for reduced motion.'}</>}>
              <Seg value={a.motion} onChange={(v) => setAppearance({ motion: v })} options={[
                { value: 'system', label: 'Match system' }, { value: 'reduce', label: 'Always reduce' },
              ]} />
            </Row>
            <Row label="Increase contrast" help="Darker body text, secondary text and borders for easier reading.">
              <Switch checked={a.contrast === 'high'} onChange={(v) => setAppearance({ contrast: v ? 'high' : 'standard' })} label={a.contrast === 'high' ? 'On' : 'Off'} />
            </Row>
          </Card>

          <Card id="logs" title="Logs & code" className="g-ap-section">
            <Row label="Log text size" help="Job logs on run pages.">
              <Range value={a.logSize} min={11} max={16} step={0.5} onChange={(v) => setAppearance({ logSize: v })} />
            </Row>
            <Row label="Wrap long log lines" help="Off keeps each line on one row and scrolls sideways. You can still toggle it per log.">
              <Switch checked={a.logWrap} onChange={(v) => setAppearance({ logWrap: v })} label={a.logWrap ? 'Wrap' : 'No wrap'} />
            </Row>
            <Row label="Line numbers" help="Show the line-number gutter in job logs.">
              <Switch checked={a.logLineNumbers} onChange={(v) => setAppearance({ logLineNumbers: v })} label={a.logLineNumbers ? 'Shown' : 'Hidden'} />
            </Row>
            <Row label="Follow live output" help="Auto-scroll running jobs to the newest line when a log opens.">
              <Switch checked={a.logFollow} onChange={(v) => setAppearance({ logFollow: v })} label={a.logFollow ? 'On' : 'Off'} />
            </Row>
            <Row label="Editor & code size" help="The goose.yml editor and code snippets.">
              <Range value={a.codeSize} min={11} max={16} step={0.5} onChange={(v) => setAppearance({ codeSize: v })} />
            </Row>
          </Card>

          <Card id="time" title="Date & time" className="g-ap-section">
            <Row label="Timestamps" help="How run, agent and audit times appear across the app.">
              <Seg value={a.time} onChange={(v) => setAppearance({ time: v })} options={[
                { value: 'relative', label: 'Relative', icon: 'clock' }, { value: 'absolute', label: 'Date & time', icon: 'calendar' },
              ]} />
              <TimeExample />
            </Row>
            <Row label="Clock" help="Used whenever an exact time is shown.">
              <Seg value={a.clock} onChange={(v) => setAppearance({ clock: v })} options={[
                { value: 'auto', label: 'Browser default' }, { value: '12h', label: '12-hour' }, { value: '24h', label: '24-hour' },
              ]} />
            </Row>
          </Card>
        </div>

        <aside className="g-ap__aside">
          <Preview />
          <Card flat>
            <div className="gr-stack" style={{ gap: 8 }}>
              <div className="gr-row"><Icon name="info" sm /><b className="gr-label">How this is saved</b></div>
              <p className="gr-caption">Preferences are stored in this browser for instant loading and synced to your account, so they follow you to other devices. They don't change anything for other users.</p>
              <p className="gr-caption">{changed ? `${changed} setting${changed === 1 ? '' : 's'} changed from the defaults.` : 'Everything is on the defaults.'}</p>
            </div>
          </Card>
        </aside>
      </div>

      <Confirm open={confirmReset} title="Reset appearance?" confirm="Reset" message="All appearance settings return to their defaults on every device you use."
        onClose={() => setConfirmReset(false)} onConfirm={() => { resetAppearance(); toast('Appearance reset to defaults') }} />
    </>
  )
}

function Row({ label, help, children }: { label: string; help?: React.ReactNode; children: React.ReactNode }) {
  return (
    <div className="g-ap-row">
      <div className="g-ap-row__label"><b>{label}</b>{help && <small>{help}</small>}</div>
      <div className="g-ap-row__control">{children}</div>
    </div>
  )
}

function ThemeChoice({ value, label, note, current, children }: { value: Prefs['theme']; label: string; note?: string; current: Prefs['theme']; children: React.ReactNode }) {
  return (
    <button type="button" role="radio" aria-checked={current === value} className="g-ap-choice" onClick={() => setAppearance({ theme: value })}>
      {children}
      <div className="g-ap-choice__foot"><span className="g-ap-radio" />{label}{note && <small>{note}</small>}</div>
    </button>
  )
}

function Mini({ dark }: { dark?: boolean }) {
  return (
    <div className={cx('g-mini', dark && 'g-mini--dark')} aria-hidden="true">
      <div className="g-mini__side" />
      <div className="g-mini__main"><div className="g-mini__bar" /><div className="g-mini__card"><i /><i /><i /></div></div>
    </div>
  )
}

function Range({ value, min, max, step, onChange }: { value: number; min: number; max: number; step: number; onChange: (v: number) => void }) {
  const pct = ((value - min) / (max - min)) * 100
  return (
    <div className="g-ap-range">
      <span className="gr-caption" aria-hidden="true" style={{ fontSize: 11 }}>A</span>
      <input type="range" className="gr-range" min={min} max={max} step={step} value={value} style={{ ['--v' as string]: `${pct}%` }}
        onChange={(e) => onChange(Number(e.target.value))} aria-valuetext={`${value} pixels`} />
      <span aria-hidden="true" style={{ fontSize: 16, color: 'var(--muted)' }}>A</span>
      <output>{value}px</output>
    </div>
  )
}

function TimeExample() {
  useAppearance() // re-render when clock/time prefs change
  const sample = new Date(Date.now() - 42 * 60 * 1000).toISOString()
  return <span className="gr-caption">e.g. <b style={{ color: 'var(--heading)' }}>{ago(sample)}</b></span>
}

function SyncStatus() {
  const s = useSyncState()
  const label = s === 'synced' ? 'Synced to your account' : s === 'saving' ? 'Saving…' : s === 'error' ? 'Saved in this browser only' : 'Saved in this browser'
  return <span className={cx('g-ap-sync', s === 'synced' && 'is-synced', s === 'error' && 'is-error')} title={s === 'error' ? 'Could not reach the server; changes are kept locally and retried on your next change.' : undefined}><span className="gr-dot" />{label}</span>
}

const SAMPLE_LOG = [
  '\x1b[2m$ npm ci\x1b[0m',
  'added 812 packages in 9.4s',
  '\x1b[1m$ npm test -- --reporter=dot\x1b[0m',
  '\x1b[32m✓\x1b[0m 214 passing \x1b[2m(3.2s)\x1b[0m',
  '\x1b[33mwarn\x1b[0m deprecated option "legacyPeerDeps" in .npmrc; set it per command instead to keep this line nice and long for wrapping',
  '\x1b[31m✗\x1b[0m 1 failing: api/users.test.ts › rejects short passwords',
]

function Preview() {
  const a = useAppearance()
  return (
    <Card title="Live preview" className="g-ap-preview" action={<Badge tone="outline">{resolvedTheme(a)}</Badge>}>
      <div className="gr-stack" style={{ gap: 14 }}>
        <div className="g-ap-preview__row">
          <Button variant="primary" pill size="sm" icon="refresh">Run pipeline</Button>
          <Button variant="secondary" size="sm">Cancel</Button>
          <a className="g-link" href="#" onClick={(e) => e.preventDefault()} style={{ fontSize: 13 }}>View logs</a>
        </div>
        <div className="g-ap-preview__row">
          <StatusBadge status="success" /><StatusBadge status="running" /><StatusBadge status="failed" /><Badge tone="red">main</Badge>
        </div>
        <Input icon="search" placeholder="Search pipelines" readOnly aria-label="Sample search field" />
        <div className="gr-tablewrap"><table className="gr-table"><tbody>
          <tr><td className="is-strong">web / deploy #128</td><td className="gr-muted" style={{ textAlign: 'right' }}>{ago(new Date(Date.now() - 5 * 60e3).toISOString())}</td></tr>
          <tr><td className="is-strong">api / test #902</td><td className="gr-muted" style={{ textAlign: 'right' }}>{fmtAbsolute(new Date(Date.now() - 3 * 3600e3))}</td></tr>
        </tbody></table></div>
        <div className="g-log">
          <div className="g-log__body">
            <div className="g-log__lines">
              {SAMPLE_LOG.map((l, n) => (
                <div key={n} className="g-line" style={a.logWrap ? undefined : { whiteSpace: 'pre' }}>
                  <span className="g-line__no">{n + 1}</span><span className="g-line__text">{ansiToNodes(l, n)}</span>
                </div>
              ))}
            </div>
          </div>
        </div>
        <CodeBlock copy={false}>{'jobs:\n  test:\n    image: node:22\n    steps:\n      - run: npm test'}</CodeBlock>
      </div>
    </Card>
  )
}

function useMedia(q: string) {
  const [m, setM] = useState(() => matchMedia(q).matches)
  useEffect(() => {
    const mq = matchMedia(q)
    const h = () => setM(mq.matches)
    mq.addEventListener('change', h)
    return () => mq.removeEventListener('change', h)
  }, [q])
  return m
}
