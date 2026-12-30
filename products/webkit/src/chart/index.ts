/* CreatorBot chart kit. Depends on react only: every label and number formatter comes in as a prop.
   Time always runs left to right inside an LTR svg; text (labels) is whatever the caller passes (Persian ok).
   Each chart has: empty state, hover + keyboard tooltip (focus the chart, arrow keys), aria-label sentence,
   and a visually hidden data table. Colours come from tokens.css (--c1..--c6, --c-hot, --c-bar, --c-grid, --c-track).
   The styles are chart.css (imported by boot.tsx). */
export { AreaChart, type AreaPoint } from './AreaChart'
export { Bars, type BarItem } from './Bars'
export { Donut, type Slice } from './Donut'
export { Progress, type ProgressTone } from './Progress'
export { Spark } from './Spark'
export type { Fmt } from './parts'
