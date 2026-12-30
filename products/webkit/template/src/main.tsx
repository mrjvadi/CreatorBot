// Import order is the CSS cascade order: the app's pages (and their css) first,
// then the kit's styles, then app.css last, as the panels have always loaded.
import { App } from './App'
import { mount } from '@kit/boot'
import './app.css'

mount(App)
