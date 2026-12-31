// Adapted from the official shadcn/ui new-york-v4 Input registry.
import * as React from 'react'
import { cn } from '../../lib/utils'

function Input({ className, type, ...props }: React.ComponentProps<'input'>) {
  return (
    <input
      type={type}
      data-slot="input"
      className={cn(
        'nil:flex nil:h-10 nil:w-full nil:min-w-0 nil:rounded-md nil:border nil:border-input nil:bg-background nil:px-3 nil:py-2 nil:text-base nil:shadow-xs nil:transition-[color,box-shadow] nil:outline-none nil:placeholder:text-muted-foreground nil:focus-visible:border-ring nil:focus-visible:ring-[3px] nil:focus-visible:ring-ring/50 nil:disabled:pointer-events-none nil:disabled:cursor-not-allowed nil:disabled:opacity-50 nil:aria-[invalid=true]:border-destructive nil:md:text-sm',
        className,
      )}
      {...props}
    />
  )
}
export { Input }
