import { NextResponse } from 'next/server';
import jwt from 'jsonwebtoken';

const JWT_SECRET = process.env.JWT_SECRET;
const BOT_URL = process.env.BOT_URL || 'http://localhost:8080';
const INTERNAL_SHARED_SECRET = process.env.INTERNAL_SHARED_SECRET;

export async function POST(request: Request) {
  // ── Guard: JWT secret must be configured ──────────────────────────────────
  if (!JWT_SECRET) {
    console.error('[SECURITY] JWT_SECRET env var not set — refusing to issue tokens');
    return NextResponse.json({ error: 'Server misconfiguration' }, { status: 500 });
  }

  try {
    const body = await request.json();
    const { email, password } = body;
    const normalizedEmail = typeof email === 'string' ? email.toLowerCase() : email;

    // ── Input validation (never touch network with malformed input) ────────────────
    if (typeof normalizedEmail !== 'string' || typeof password !== 'string') {
      return NextResponse.json({ error: 'Invalid credentials' }, { status: 401 });
    }
    if (normalizedEmail.length > 254 || password.length > 128 || password.length < 1) {
      return NextResponse.json({ error: 'Invalid credentials' }, { status: 401 });
    }

    // ── Query Bot Backend for Credentials Verification ──────────────
    const botRes = await fetch(`${BOT_URL}/login`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'Authorization': `Bearer ${INTERNAL_SHARED_SECRET}`,
      },
      body: JSON.stringify({ email: normalizedEmail, password }),
      next: { revalidate: 0 },
    });

    if (!botRes.ok) {
      return NextResponse.json({ error: 'Invalid credentials' }, { status: 401 });
    }

    const user = await botRes.json() as {
      id: number;
      email: string;
      role: string;
    };

    // ── Issue JWT ─────────────────────────────────────────────────────────────
    const token = jwt.sign(
      { userId: user.id, email: user.email, role: user.role },
      JWT_SECRET,
      { expiresIn: '24h', algorithm: 'HS256' }
    );

    const response = NextResponse.json({ message: 'Login successful', role: user.role }, { status: 200 });

    response.cookies.set('auth_token', token, {
      httpOnly: true,                                          // JS cannot read it
      secure: process.env.NODE_ENV === 'production',          // HTTPS only in prod
      sameSite: 'strict',                                     // CSRF protection
      maxAge: 86400,                                          // 24 hours
      path: '/',
    });

    return response;
  } catch (error) {
    console.error('[auth] Login error:', error);
    return NextResponse.json({ error: 'Internal server error' }, { status: 500 });
  }
}

