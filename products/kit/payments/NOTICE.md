# Third-party notice

Parts of the online gateway drivers (`gateway/`) are ported from AmoBot
(`app/Modules/Payments/Drivers`), which is under the MIT license. A driver that
follows it says so in its package comment.

```
MIT License

Copyright (c) 2026 AmoBot contributors

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

## The engine

Some rules of the engine follow AmoBot (`app/Modules/Payments`, same license and
copyright as above): the bank-SMS sources (`bankfeed/`, `Deposits/Sources`),
matching a transfer by a sum of its own (`deposits.go`), and ideas of the
method settings and checkout order. No file was copied; they are rewritten in Go.
