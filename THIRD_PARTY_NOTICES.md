# Composants tiers

Les fichiers suivants sont embarqués dans le binaire de kura-ctl.

## htmx 2.0.11

`internal/web/static/htmx.min.js` — https://htmx.org

Zero-Clause BSD

Permission to use, copy, modify, and/or distribute this software for any purpose
with or without fee is hereby granted.

THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES WITH
REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF MERCHANTABILITY AND
FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR ANY SPECIAL, DIRECT,
INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES WHATSOEVER RESULTING FROM LOSS
OF USE, DATA OR PROFITS, WHETHER IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER
TORTIOUS ACTION, ARISING OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF
THIS SOFTWARE.

## Chart.js 4.6.1

`internal/web/static/chart.umd.min.js` — https://www.chartjs.org

The MIT License (MIT)

Copyright (c) 2014-2026 Chart.js Contributors

Permission is hereby granted, free of charge, to any person obtaining a copy of
this software and associated documentation files (the "Software"), to deal in
the Software without restriction, including without limitation the rights to
use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
the Software, and to permit persons to whom the Software is furnished to do so,
subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS
FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR
COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER
IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN
CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

## Modules Go

Les modules Go (AWS SDK for Go v2 : Apache 2.0 ; modernc.org/sqlite : BSD-3-Clause ;
zalando/go-keyring : MIT, et leurs dépendances) gardent leurs licences respectives,
consultables dans le cache de modules (`go mod download -json`) ou sur pkg.go.dev.

## Métriques des polices standard Adobe (AFM « Core 14 »)

`internal/pdf/widths.go` — largeurs des caractères de Helvetica et Helvetica-Bold, extraites
des fichiers AFM d'Adobe (aucune police n'est embarquée : le PDF nomme les polices standard
que tout lecteur PDF fournit).

Copyright (c) 1985, 1987, 1989, 1990, 1997 Adobe Systems Incorporated. All Rights Reserved.

This file and the 14 PostScript(R) AFM files it accompanies may be used, copied, and
distributed for any purpose and without charge, with or without modification, provided
that all copyright notices are retained; that the AFM files are not distributed without
this file; that all modifications to this file or any of the AFM files are prominently
noted in the modified file(s); and that this paragraph is not modified. Adobe Systems has
no responsibility or obligation to support the use of the AFM files.

Modification : seules les largeurs des caractères (WX) sont reprises, rangées dans l'ordre
du codage WinAnsi.
