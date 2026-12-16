---
title: Notes on Fourier Analysis
author: inkcap showcase
---

# Notes on Fourier Analysis

The Fourier transform of an integrable function $f$ on the real line is

$$
\hat f(\xi) = \int_{-\infty}^{\infty} f(x)\, e^{-2\pi i x \xi}\, dx,
$$

and when $\hat f$ is integrable too, the inversion formula recovers $f$ at
every point of continuity:

$$
f(x) = \int_{-\infty}^{\infty} \hat f(\xi)\, e^{2\pi i x \xi}\, d\xi .
$$

## The Gaussian is its own transform

Let $g(x) = e^{-\pi x^2}$. Differentiating under the integral sign and
integrating by parts gives $\hat g'(\xi) = -2\pi\xi\,\hat g(\xi)$, the same
equation $g$ satisfies, and $\hat g(0) = \int e^{-\pi x^2}\,dx = 1$. Hence
$\hat g = g$.[^gauss]

## Plancherel and Parseval

The transform extends to an isometry of $L^2$:

$$
\int_{-\infty}^{\infty} |f(x)|^2\, dx = \int_{-\infty}^{\infty} |\hat f(\xi)|^2\, d\xi .
$$

For a $1$-periodic function the discrete version, applied to $f(x) = x$,
yields Euler's sum $\sum_{n\ge1} 1/n^2 = \pi^2/6$.

## Convolution

| Operation | In $x$ | In $\xi$ |
|---|---|---|
| shift | $f(x - a)$ | $e^{-2\pi i a\xi}\,\hat f(\xi)$ |
| scaling | $f(ax)$ | $\frac{1}{\vert a\vert}\,\hat f(\xi/a)$ |
| convolution | $(f * g)(x)$ | $\hat f(\xi)\,\hat g(\xi)$ |
| derivative | $f'(x)$ | $2\pi i\xi\,\hat f(\xi)$ |

The discrete Fourier transform of $N$ samples is a matrix product,
$\hat{\mathbf x} = F_N \mathbf x$, with

$$
F_N = \begin{pmatrix}
1 & 1 & \cdots & 1 \\
1 & \omega & \cdots & \omega^{N-1} \\
\vdots & \vdots & \ddots & \vdots \\
1 & \omega^{N-1} & \cdots & \omega^{(N-1)^2}
\end{pmatrix},
\qquad \omega = e^{-2\pi i/N}.
$$

[^gauss]: The normalisation $\int e^{-\pi x^2}\,dx = 1$ follows from squaring
    the integral and changing to polar coordinates.
