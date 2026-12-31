// Adapted from the official shadcn/ui new-york-v4 Separator registry.
import * as React from 'react'
import * as SeparatorPrimitive from '@radix-ui/react-separator'
import { cn } from '../../lib/utils'

function Separator({ className, orientation = 'horizontal', decorative = true, ...props }: React.ComponentProps<typeof SeparatorPrimitive.Root>) {
  return (
    <SeparatorPrimitive.Root
      data-slot="separator"
      decorative={decorative}
      orientation={orientation}
      className={cn('nil:bg-border nil:shrink-0 nil:data-[orientation=horizontal]:h-px nil:data-[orientation=horizontal]:w-full nil:data-[orientation=vertical]:h-full nil:data-[orientation=vertical]:w-px', className)}
      {...props}
    />
  )
}
export { Separator }
