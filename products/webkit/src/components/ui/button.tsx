// Adapted from the official shadcn/ui new-york-v4 Button registry.
// The project Tailwind prefix (nil:) keeps utilities from colliding with
// the panels' existing CSS; semantic tokens carry both themes and RTL.
import * as React from 'react'
import { Slot } from '@radix-ui/react-slot'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '../../lib/utils'

const buttonVariants = cva(
  'nil:inline-flex nil:shrink-0 nil:items-center nil:justify-center nil:gap-2 nil:whitespace-nowrap nil:rounded-md nil:text-sm nil:font-medium nil:transition-[color,background-color,box-shadow,transform] nil:duration-200 nil:outline-none nil:focus-visible:ring-[3px] nil:focus-visible:ring-ring/50 nil:disabled:pointer-events-none nil:disabled:opacity-50 nil:active:scale-[0.98] nil:[&_svg]:pointer-events-none nil:[&_svg]:shrink-0 nil:[&_svg]:size-4',
  {
    variants: {
      variant: {
        default: 'nil:bg-primary nil:text-primary-foreground nil:shadow-xs nil:hover:bg-primary/90',
        destructive: 'nil:bg-destructive nil:text-white nil:shadow-xs nil:hover:bg-destructive/90 nil:focus-visible:ring-destructive/40',
        outline: 'nil:border nil:border-input nil:bg-background nil:shadow-xs nil:hover:bg-accent nil:hover:text-accent-foreground',
        secondary: 'nil:bg-secondary nil:text-secondary-foreground nil:shadow-xs nil:hover:bg-secondary/80',
        ghost: 'nil:hover:bg-accent nil:hover:text-accent-foreground',
        link: 'nil:text-primary nil:underline-offset-4 nil:hover:underline',
      },
      size: {
        default: 'nil:h-10 nil:px-4 nil:py-2',
        sm: 'nil:h-9 nil:rounded-md nil:px-3',
        lg: 'nil:h-11 nil:rounded-md nil:px-6',
        icon: 'nil:size-10',
      },
    },
    defaultVariants: { variant: 'default', size: 'default' },
  },
)

function Button({ className, variant, size, asChild = false, ...props }: React.ComponentProps<'button'> & VariantProps<typeof buttonVariants> & { asChild?: boolean }) {
  const Comp = asChild ? Slot : 'button'
  return <Comp data-slot="button" data-variant={variant ?? 'default'} data-size={size ?? 'default'} className={cn(buttonVariants({ variant, size, className }))} {...props} />
}

export { Button, buttonVariants }
