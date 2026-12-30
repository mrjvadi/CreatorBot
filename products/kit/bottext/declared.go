package bottext

import "context"

// Declared are the buttons of a screen as declared, labelled in the language of
// ctx. They are shared: do not change them.
func (b *Book) Declared(ctx context.Context, screen string) [][]Button {
	return b.in(b.code(ctx)).screens[screen].Rows
}

// Custom reports whether an owner gave the button a label of their own in the
// language of ctx.
func (b *Book) Custom(ctx context.Context, key string) bool {
	p := b.in(b.code(ctx))
	return b.snapshot(ctx).Overrides[storeKey(p.code, key)].Value != nil
}
