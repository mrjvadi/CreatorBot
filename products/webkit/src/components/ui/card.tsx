// Adapted from the official shadcn/ui new-york-v4 Card registry.
import * as React from 'react'
import { cn } from '../../lib/utils'

function Card({ className, as: As = 'div', ...props }: React.ComponentProps<'div'> & { as?: 'div' | 'section' | 'article' }) {
  return <As data-slot="card" className={cn('nil:bg-card nil:text-card-foreground nil:flex nil:min-w-0 nil:flex-col nil:gap-4 nil:rounded-xl nil:border nil:border-border nil:py-5 nil:shadow-sm', className)} {...props} />
}
function CardHeader({ className, ...props }: React.ComponentProps<'div'>) {
  return <div data-slot="card-header" className={cn('nil:grid nil:min-w-0 nil:gap-1.5 nil:px-5', className)} {...props} />
}
function CardTitle({ className, as: As = 'div', ...props }: React.ComponentProps<'div'> & { as?: 'div' | 'h2' | 'h3' }) {
  return <As data-slot="card-title" className={cn('nil:leading-none nil:font-semibold nil:break-words', className)} {...props} />
}
function CardDescription({ className, as: As = 'div', ...props }: React.ComponentProps<'div'> & { as?: 'div' | 'p' }) {
  return <As data-slot="card-description" className={cn('nil:text-muted-foreground nil:text-sm nil:break-words', className)} {...props} />
}
function CardAction({ className, ...props }: React.ComponentProps<'div'>) {
  return <div data-slot="card-action" className={cn('nil:min-w-0 nil:self-start nil:justify-self-end', className)} {...props} />
}
function CardContent({ className, ...props }: React.ComponentProps<'div'>) {
  return <div data-slot="card-content" className={cn('nil:min-w-0 nil:px-5', className)} {...props} />
}
function CardFooter({ className, ...props }: React.ComponentProps<'div'>) {
  return <div data-slot="card-footer" className={cn('nil:flex nil:flex-wrap nil:items-center nil:gap-2 nil:px-5', className)} {...props} />
}
export { Card, CardHeader, CardFooter, CardTitle, CardAction, CardDescription, CardContent }
