// Adapted from the official shadcn/ui new-york-v4 Switch registry.
import * as React from 'react'
import * as SwitchPrimitive from '@radix-ui/react-switch'
import { cn } from '../../lib/utils'

function Switch({ className, ...props }: React.ComponentProps<typeof SwitchPrimitive.Root>) {
  return (
    <SwitchPrimitive.Root
      data-slot="switch"
      className={cn(
        'nil:peer nil:inline-flex nil:justify-start nil:h-6 nil:w-11 nil:shrink-0 nil:items-center nil:rounded-full nil:border nil:border-transparent nil:shadow-xs nil:transition-colors nil:outline-none nil:focus-visible:ring-[3px] nil:focus-visible:ring-ring/50 nil:disabled:cursor-not-allowed nil:disabled:opacity-50 nil:data-[state=checked]:bg-primary nil:data-[state=unchecked]:bg-input',
        className,
      )}
      {...props}
    >
      <SwitchPrimitive.Thumb
        data-slot="switch-thumb"
        className="nil:bg-background nil:pointer-events-none nil:block nil:size-5 nil:rounded-full nil:shadow-lg nil:ring-0 nil:transition-transform nil:data-[state=checked]:translate-x-5 nil:data-[state=unchecked]:translate-x-0 nil:rtl:data-[state=checked]:-translate-x-5"
      />
    </SwitchPrimitive.Root>
  )
}
export { Switch }
