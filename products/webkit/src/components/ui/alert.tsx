// Adapted from the official shadcn/ui new-york-v4 Alert registry.
import * as React from 'react'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '../../lib/utils'

const alertVariants = cva(
  'nil:relative nil:grid nil:w-full nil:grid-cols-[auto_1fr] nil:items-start nil:gap-x-3 nil:gap-y-1 nil:rounded-lg nil:border nil:px-4 nil:py-3 nil:text-sm nil:[&_svg]:size-4 nil:[&_svg]:translate-y-0.5 nil:[&_svg]:text-current',
  {
    variants: {
      variant: {
        default: 'nil:bg-card nil:text-card-foreground nil:border-border',
        destructive: 'nil:bg-card nil:text-destructive nil:border-destructive/40',
      },
    },
    defaultVariants: { variant: 'default' },
  },
)

function Alert({ className, variant, ...props }: React.ComponentProps<'div'> & VariantProps<typeof alertVariants>) {
  return <div data-slot="alert" role="alert" className={cn(alertVariants({ variant }), className)} {...props} />
}
function AlertTitle({ className, ...props }: React.ComponentProps<'div'>) {
  return <div data-slot="alert-title" className={cn('nil:col-start-2 nil:min-h-4 nil:font-medium nil:break-words', className)} {...props} />
}
function AlertDescription({ className, ...props }: React.ComponentProps<'div'>) {
  return <div data-slot="alert-description" className={cn('nil:text-muted-foreground nil:col-start-2 nil:grid nil:justify-items-start nil:gap-1 nil:text-sm nil:break-words', className)} {...props} />
}
export { Alert, AlertTitle, AlertDescription }
