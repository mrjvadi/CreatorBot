// Adapted from the official shadcn/ui new-york-v4 Skeleton registry.
import { cn } from '../../lib/utils'

function Skeleton({ className, ...props }: React.ComponentProps<'div'>) {
  return <div data-slot="skeleton" className={cn('nil:bg-accent nil:animate-pulse nil:rounded-md nil:motion-reduce:animate-none', className)} {...props} />
}
export { Skeleton }
