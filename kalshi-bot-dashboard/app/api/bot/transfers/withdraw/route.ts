import { NextResponse } from 'next/server';

export const dynamic = 'force-dynamic';

const BOT_URL = process.env.BOT_URL || 'http://localhost:8080';

export async function POST(request: Request) {
  try {
    const body = await request.json();
    
    const res = await fetch(`${BOT_URL}/transfers/withdraw`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'Authorization': `Bearer ${process.env.INTERNAL_SHARED_SECRET}`,
      },
      body: JSON.stringify(body),
    });

    const data = await res.json();
    if (!res.ok) {
      return NextResponse.json(data, { status: res.status });
    }

    return NextResponse.json(data);
  } catch (error) {
    return NextResponse.json({ error: 'Bot connection failed' }, { status: 503 });
  }
}
