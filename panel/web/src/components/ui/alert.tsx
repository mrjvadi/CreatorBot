// shadcn/ui alert: one shared implementation lives in the product kit
// (products/webkit), so the console and every bot panel compose the same
// component instead of drifting copies.
export { Alert, AlertTitle, AlertDescription } from '@kit/components/ui/alert'
