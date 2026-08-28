import { NextResponse } from 'next/server';

export const dynamic = 'force-dynamic';

const BOT_URL = process.env.BOT_URL || 'http://localhost:8080';

export async function GET() {
  try {
    // Proxy to the Go bot's health endpoint with secret
    const res = await fetch(`${BOT_URL}/health`, {
      headers: {
        'Authorization': `Bearer ${process.env.INTERNAL_SHARED_SECRET}`,
      },
      cache: 'no-store',
      next: { revalidate: 0 },
    });

    if (!res.ok) {
      if (res.status === 401) {
         throw new Error('Bot API: Unauthorized (Secret mismatch)');
      }
      throw new Error('Bot API unreachable');
    }

    const data = await res.json();
    return NextResponse.json(data);
  } catch (error) {
    console.error('Stats fetch error:', error);
    return NextResponse.json(
      { error: 'Could not connect to bot engine' },
      { status: 503 }
    );
  }
}
