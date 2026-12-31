// Adapted from the official shadcn/ui new-york-v4 Badge registry.
import * as React from 'react'
import { Slot } from '@radix-ui/react-slot'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '../../lib/utils'

const badgeVariants = cva(
  'nil:inline-flex nil:items-center nil:justify-center nil:gap-1 nil:rounded-md nil:border nil:px-2 nil:py-0.5 nil:text-xs nil:font-medium nil:whitespace-nowrap nil:shrink-0 nil:[&_svg]:size-3 nil:[&_svg]:pointer-events-none',
  {
    variants: {
      variant: {
        default: 'nil:border-transparent nil:bg-primary nil:text-primary-foreground',
        secondary: 'nil:border-transparent nil:bg-secondary nil:text-secondary-foreground',
        destructive: 'nil:border-transparent nil:bg-destructive nil:text-white',
        outline: 'nil:border-border nil:text-foreground',
      },
    },
    defaultVariants: { variant: 'default' },
  },
)

function Badge({ className, variant, asChild = false, ...props }: React.ComponentProps<'span'> & VariantProps<typeof badgeVariants> & { asChild?: boolean }) {
  const Comp = asChild ? Slot : 'span'
  return <Comp data-slot="badge" data-variant={variant ?? 'default'} className={cn(badgeVariants({ variant }), className)} {...props} />
}
export { Badge, badgeVariants }
