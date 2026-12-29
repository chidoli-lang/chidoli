# Appendix K. Order book sample

The v0.3.0 sample, `book.chi`. The compiler must compile it, and `chidoli fmt --check` must accept it. Orders stand in a pool, a map finds them by their numbers, and a list keeps the trades. Each message is one attempt (34), and `step` changes things
before it knows whether the message is right, so a wrong message leaves the book half changed until the attempt puts it back.

`main` plays 40 right messages, then the same ones with ten wrong ones between them: orders that do not exist, more than an order holds, an amount whose price does not fit in an `i64`, more orders than the book has room for, and a number that is there already. The two books are the same at the end.
The program prints `40`, `0`, `0`, `40`, `4`, `6`, `13387340002287522798` and `true`, writes six lines for caught stops to standard error, with the codes R0301, R0506, R0101, R0301, R0506 and R0101 in this order, and ends with exit code 0.

The room of each attempt is 40 + 8 + 8 and 96 + 192 for the book, 40 + 64 + 64 + 96 for the map and 24 + 1,024 for the list, together 1,656 bytes. With `arena room(1655) {` the program stops with R0503 at the first `attempt`.

```text
struct Order {
    number: i64
    price: i64
    amount: i64
}

struct Trade {
    number: i64
    amount: i64
}

struct Book {
    orders: Pool[Order]
    cash: i64
    steps: i64
}

union Message {
    Add(Order)
    AddMany(i64)
    Fill(Trade)
    Cancel(i64)
}

union Wrong {
    Unknown(i64)
    TooMuch(i64)
}

struct Counts {
    done: i64
    refused: i64
    stopped: i64
}

fn add(book: mut Book, handles: mut Map[i64, Handle[Order]], order: Order) {
    let h = insert(mut book.orders, order)
    match put(mut handles, order.number, h) {
        Some(old) {
            assert(false)
        }
        None {}
    }
}

fn fill(book: mut Book, handles: mut Map[i64, Handle[Order]], trades: mut List[Trade], trade: Trade) -> Result[i64, Wrong] {
    append(mut trades, trade)
    let h = ok_or(get(handles, trade.number), Wrong.Unknown(trade.number))?
    var order = ok_or(get(book.orders, h), Wrong.Unknown(trade.number))?
    book.cash += order.price * trade.amount
    order.amount -= trade.amount
    if order.amount < 0 {
        return Err(Wrong.TooMuch(-order.amount))
    }
    if order.amount == 0 {
        let row = remove(mut book.orders, h)
        let key = remove(mut handles, trade.number)
    } else {
        let row = set(mut book.orders, h, order)
    }
    return Ok(trade.amount)
}

fn step(book: mut Book, handles: mut Map[i64, Handle[Order]], trades: mut List[Trade], message: Message) -> Result[i64, Wrong] {
    book.steps += 1
    match message {
        Message.Add(order) {
            add(mut book, mut handles, order)
            return Ok(order.amount)
        }
        Message.AddMany(n) {
            for i in 0..n {
                add(mut book, mut handles, Order{number: 1000 + i, price: 1, amount: 1})
            }
            return Ok(n)
        }
        Message.Fill(trade) {
            return Ok(fill(mut book, mut handles, mut trades, trade)?)
        }
        Message.Cancel(number) {
            let h = ok_or(remove(mut handles, number), Wrong.Unknown(number))?
            let row = remove(mut book.orders, h)
            return Ok(0)
        }
    }
}

fn right(i: i64) -> Message {
    let number = i / 4
    if i % 4 == 0 {
        return Message.Add(Order{number: number, price: 90 + i * 7 % 21, amount: 10 + i % 5})
    }
    if i % 4 == 1 {
        return Message.Fill(Trade{number: number, amount: 4})
    }
    if i % 4 == 2 and number >= 3 {
        return Message.Cancel(number - 3)
    }
    return Message.Fill(Trade{number: number, amount: 1 + i % 3})
}

fn wrong(i: i64) -> Message {
    let number = i / 4
    if i % 5 == 0 {
        return Message.Fill(Trade{number: number + 500, amount: 1})
    }
    if i % 5 == 1 {
        return Message.Fill(Trade{number: number, amount: 100})
    }
    if i % 5 == 2 {
        return Message.Fill(Trade{number: number, amount: 1000000000000000000})
    }
    if i % 5 == 3 {
        return Message.AddMany(9)
    }
    return Message.Add(Order{number: number, price: 1, amount: 1})
}

fn send(room: mut Arena, counts: mut Counts, book: mut Book, handles: mut Map[i64, Handle[Order]], trades: mut List[Trade], message: Message) {
    match attempt(mut room, step(mut book, mut handles, mut trades, message)) {
        Ok(result) {
            match result {
                Ok(amount) {
                    counts.done += 1
                }
                Err(why) {
                    counts.refused += 1
                }
            }
        }
        Err(stop) {
            counts.stopped += 1
        }
    }
}

fn mix(sum: u64, n: i64) -> u64 {
    return wrapping_mul(wrapping_add(sum, u64(n)), 1099511628211)
}

fn check(book: ref Book, handles: ref Map[i64, Handle[Order]], trades: ref []Trade) -> u64 {
    var sum = mix(mix(14695981039346656037, book.cash), book.steps)
    for i in 0..book.orders.rows.len {
        sum = mix(mix(sum, book.orders.rows[i].number), book.orders.rows[i].amount)
    }
    for i in 0..handles.keys.len {
        sum = mix(sum, handles.keys[i])
    }
    for i in 0..trades.len {
        sum = mix(mix(sum, trades[i].number), trades[i].amount)
    }
    return sum
}

fn play(with_wrong: bool) -> u64 {
    var counts = Counts{done: 0, refused: 0, stopped: 0}
    var sum: u64 = 0
    arena storage(1536) {
        arena room(1656) {
            var book = Book{orders: alloc_pool(mut storage, 8), cash: 0, steps: 0}
            var handles: Map[i64, Handle[Order]] = alloc_map(mut storage, 8)
            var trades: List[Trade] = alloc_list(mut storage, 64)
            for i in 0..40 {
                send(mut room, mut counts, mut book, mut handles, mut trades, right(i))
                if with_wrong and i % 4 == 0 {
                    send(mut room, mut counts, mut book, mut handles, mut trades, wrong(i))
                }
            }
            sum = check(book, handles, trades)
        }
    }
    print(counts.done)
    print(counts.refused)
    print(counts.stopped)
    return sum
}

fn main() {
    let without = play(false)
    let with = play(true)
    print(without)
    print(with == without)
}
```
