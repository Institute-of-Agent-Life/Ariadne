import { Component, type ReactNode } from 'react'

// The last resort if a page cannot be drawn at all. The rest of the window goes on,
// and what broke is not quoted, because it may be damaged content.
export class Boundary extends Component<{ children: ReactNode; leave?: () => void }, { broken: boolean }> {
  state = { broken: false }
  static getDerivedStateFromError = () => ({ broken: true })
  render() {
    const { children, leave } = this.props
    if (!this.state.broken) return children
    return <div className="blank" role="alert" data-testid="page-broken"><h2>这一页没能显示</h2>
      <p>有一处内容和预期不一样。你填过的草稿和还没有答复的请求都还在。</p>
      <button onClick={() => this.setState({ broken: false })}>再试一次</button>{leave && <> <button onClick={leave}>回科技树</button></>}</div>
  }
}
