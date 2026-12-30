import { Keyboard } from 'lucide-react'
import { BotButtons } from '@kit/bottext'
import { call } from '../../api'
import type { PageRoute } from '../../routes'

export const ButtonsPage = () => <BotButtons call={call} />

const route: PageRoute = { path: '/', nav: { label: 'Buttons', icon: Keyboard, order: 10, phone: true }, element: () => <ButtonsPage /> }
export default route
