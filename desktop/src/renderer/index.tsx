import { createRoot } from 'react-dom/client'
import { installGlassFilters } from 'meniscus-glass'
import { useGlass } from 'meniscus-glass/react'
import 'meniscus-glass/glass.css'
import 'meniscus-glass/controls.css'
import './theme.css'
import './style.css'
import './tree.css'
import './maps.css'
import './research.css'
import './library.css'
import { App } from './App'
import { CloseDialog } from './desk/CloseDialog'

installGlassFilters()

function Workbench() {
  const glass = useGlass<HTMLElement>({ lens: 'pane', sized: true })
  return <><App glassRef={glass.ref} /><CloseDialog /></>
}

createRoot(document.getElementById('root')!).render(<Workbench />)
