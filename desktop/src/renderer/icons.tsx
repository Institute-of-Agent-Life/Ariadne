const paths = {
  tree: 'M6 6H3v12h3M6 12h5m0 0V5h5m-5 7v7h5m0-16h5v5h-5zm0 13h5v5h-5z',
  theory: 'M3 9h5v5H3z M16 3h5v5h-5z M16 16h5v5h-5z M8 11l8-5m-8 7 8 5M18 8v8',
  flow: 'M4 5C4 1 20 1 20 5v14c0 4-16 4-16 0V5m0 0c0 4 16 4 16 0M4 12c0 4 16 4 16 0',
  desk: 'M3 7h18v13H3zM8 7V4h8v3M3 12h18M10 12v3h4v-3',
  book: 'M12 6Q7 2 2 5v15q5-3 10 0 5-3 10 0V5q-5-3-10 1v14',
  lab: 'M9 3h6m-5 0v7L4 19q-.7 2 2 2h12q2.7 0 2-2l-6-9V3M7 15h10m-6 3h1',
  table: 'M3 4h18v16H3zM3 9h18M3 14h18M9 9v11M15 9v11',
  add: 'M5 12h14M12 5v14',
  minus: 'M5 12h14',
  fit: 'M3 9V4h5m8 0h5v5M3 15v5h5m8 0h5v-5',
  center: 'M12 2v4m0 12v4M2 12h4m12 0h4M4 12a8 8 0 1 0 16 0 8 8 0 0 0-16 0M10 12a2 2 0 1 0 4 0 2 2 0 0 0-4 0',
  flag: 'M5 21V4q3-3 7 0t7 0v10q-3 3-7 0t-7 0',
  fork: 'M3 12h4c5 0 4-7 9-7h4m-3-3 3 3-3 3M7 12c5 0 4 7 9 7h4m-3-3 3 3-3 3',
  shield: 'M12 3 4 6v5q0 6 8 10 8-4 8-10V6zM8 12l3 3 5-6',
  barred: 'M12 3 4 6v5q0 6 8 10 8-4 8-10V6zM5 5l14 14',
  close: 'M6 6l12 12M6 18 18 6',
  idea: 'M9 17h6v-2a7 7 0 1 0-6 0zM10 20h4m-4-10 2 2 2-2',
  clock: 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18M12 7v5l3 2',
  alert: 'M12 3 2 20h20zM12 9v5m0 2.6v.4',
  pen: 'M4 20l1-5L16 4l4 4L9 19zM14 6l4 4',
  eye: 'M2 12q10-14 20 0-10 14-20 0M9 12a3 3 0 1 0 6 0 3 3 0 0 0-6 0',
  chat: 'M4 4h16v12h-9l-5 4v-4H4zM8 8h8M8 12h5',
  folder: 'M3 6h6l2 3h10v11H3z',
  compass: 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18M15.5 8.5l-2 5-5 2 2-5z',
  undo: 'M9 5 3 11l6 6m-6-6h10q7 0 7 8',
  side: 'M3 4h18v16H3zM14 4v16',
  wide: 'M8 7l-5 5 5 5M16 7l5 5-5 5M3 12h18'
}
export type IconName = keyof typeof paths

export function Icon({ name }: { name: IconName }) {
  return <svg className="icon" viewBox="0 0 24 24" aria-hidden="true"><path d={paths[name]} /></svg>
}

export function Logo() {
  return <svg className="logo" viewBox="0 0 32 32" aria-hidden="true">
    <ellipse cx="16" cy="16" rx="16" ry="7" transform="rotate(-38 16 16)" />
    <path d="M16 2 Q17 15 28 16 Q17 17 16 30 Q15 17 4 16 Q15 15 16 2Z" />
    <circle cx="26.5" cy="5.5" r="2.8" />
  </svg>
}
