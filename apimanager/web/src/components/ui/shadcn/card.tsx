// Adapted from the official shadcn/ui new-york-v4 Card registry.
import * as React from 'react'
import { cn } from '@/lib/utils'

function Card({ className, as: As = 'div', ...props }: React.ComponentProps<'div'> & { as?: 'div' | 'section' | 'article' }) {
  return <As data-slot="card" className={cn('bg-card text-card-foreground flex min-w-0 flex-col gap-4 rounded-xl border border-border py-5 shadow-sm', className)} {...props} />
}
function CardHeader({ className, ...props }: React.ComponentProps<'div'>) {
  return <div data-slot="card-header" className={cn('grid min-w-0 gap-1.5 px-5', className)} {...props} />
}
function CardTitle({ className, as: As = 'div', ...props }: React.ComponentProps<'div'> & { as?: 'div' | 'h2' | 'h3' }) {
  return <As data-slot="card-title" className={cn('leading-none font-semibold break-words', className)} {...props} />
}
function CardDescription({ className, as: As = 'div', ...props }: React.ComponentProps<'div'> & { as?: 'div' | 'p' }) {
  return <As data-slot="card-description" className={cn('text-muted-foreground text-sm break-words', className)} {...props} />
}
function CardAction({ className, ...props }: React.ComponentProps<'div'>) {
  return <div data-slot="card-action" className={cn('min-w-0 self-start justify-self-end', className)} {...props} />
}
function CardContent({ className, ...props }: React.ComponentProps<'div'>) {
  return <div data-slot="card-content" className={cn('min-w-0 px-5', className)} {...props} />
}
function CardFooter({ className, ...props }: React.ComponentProps<'div'>) {
  return <div data-slot="card-footer" className={cn('flex flex-wrap items-center gap-2 px-5', className)} {...props} />
}
export { Card, CardHeader, CardFooter, CardTitle, CardAction, CardDescription, CardContent }
