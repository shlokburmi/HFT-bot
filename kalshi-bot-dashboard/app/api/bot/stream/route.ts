import { NextResponse } from 'next/server';

export const dynamic = 'force-dynamic';

const BOT_URL = process.env.BOT_URL || 'http://localhost:8080';

export async function GET(request: Request) {
  try {
    const res = await fetch(`${BOT_URL}/stream`, {
      headers: {
        'Authorization': `Bearer ${process.env.INTERNAL_SHARED_SECRET}`,
      },
      signal: request.signal,
    });

    if (!res.ok) {
      return NextResponse.json({ error: 'Bot API stream unreachable' }, { status: 503 });
    }

    // Proxy the stream back to the client
    const headers = new Headers({
      'Content-Type': 'text/event-stream',
      'Cache-Control': 'no-cache',
      'Connection': 'keep-alive',
    });

    return new Response(res.body, { headers });
  } catch (error) {
    return NextResponse.json({ error: 'Bot connection failed' }, { status: 503 });
  }
}
