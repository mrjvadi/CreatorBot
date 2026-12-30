// Keeps a page that received data it cannot draw from taking the whole panel
// down: the shell stays, the page area shows an error with a retry.

import { Component, type ErrorInfo, type ReactNode } from 'react'
import { useT } from '../i18n'
import { Notice } from './feedback'

function Failed({ retry }: { retry: () => void }) {
  const { t } = useT()
  return <Notice kind="error" retry={retry}>{t('This section did not load')}</Notice>
}

type Props = { children: ReactNode }
type State = { failed: boolean }

/** Catches render errors below it. Remount it (a `key`) when the route changes. */
export class ErrorBoundary extends Component<Props, State> {
  state: State = { failed: false }

  static getDerivedStateFromError(): State {
    return { failed: true }
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error('panel section failed', error, info.componentStack)
  }

  render() {
    return this.state.failed ? <Failed retry={() => this.setState({ failed: false })} /> : this.props.children
  }
}
