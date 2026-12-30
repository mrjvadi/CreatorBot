// Adapted from the official shadcn/ui new-york-v4 Card registry.
// Existing console classes retain ownership of spacing and surface styles.
import * as React from 'react'
import { clsx as cn } from 'clsx'

type CardProps = React.ComponentProps<'div'> & { as?: 'div' | 'section' | 'article' }

function Card({ className, as: As = 'div', ...props }: CardProps) {
  return <As data-slot="card" className={cn('nil:min-w-0', className)} {...props} />
}

function CardHeader({ className, ...props }: React.ComponentProps<'div'>) {
  return <div data-slot="card-header" className={cn('nil:min-w-0', className)} {...props} />
}

function CardTitle({ className, as: As = 'div', ...props }: React.ComponentProps<'div'> & { as?: 'div' | 'h2' | 'h3' }) {
  return <As data-slot="card-title" className={cn('nil:font-semibold', className)} {...props} />
}

function CardDescription({ className, as: As = 'div', ...props }: React.ComponentProps<'div'> & { as?: 'div' | 'p' }) {
  return <As data-slot="card-description" className={cn('nil:text-sm', className)} {...props} />
}

function CardAction({ className, ...props }: React.ComponentProps<'div'>) {
  return <div data-slot="card-action" className={cn('nil:min-w-0', className)} {...props} />
}

function CardContent({ className, ...props }: React.ComponentProps<'div'>) {
  return <div data-slot="card-content" className={cn('nil:min-w-0', className)} {...props} />
}

function CardFooter({ className, ...props }: React.ComponentProps<'div'>) {
  return <div data-slot="card-footer" className={cn('nil:min-w-0', className)} {...props} />
}

export { Card, CardHeader, CardFooter, CardTitle, CardAction, CardDescription, CardContent }
