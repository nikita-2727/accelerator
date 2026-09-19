package gateway

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/gorilla/websocket"
)

// gateway/client.go - методы для чтения и записи сообщений в сокет
// также метод для улучшения запроса с http на websocket
// у клиента есть канал send в который пушатся уведомления из хаба

// константы таймаутов для работы с вебсокетом. ниже схема где они относительно друг друга находятся
const (
	// время на запись одного сообщения в сокет
	// если сервер не успевает записать сообщение за это время - разрываем соединение (переполнение буфера)
	writeWait = 10 * time.Second

	// время между ping от сервера (как часто проверяется соединение)
	pingPeriod = 60 * time.Second

	// время на ожидание pong от клиента после отправки ping (чуть больше ping)
	pongWait = pingPeriod + (pingPeriod / 10) // = 66s
)

// время ->
// 0s                 60s         66s       ...
// |                  |           |
// |<-- pingPeriod -->|           |
// |                  |           |
// |<--------- pongWait --------->| если pong не пришел за 66 сек - разрываем сокет.
// |                  |           | пришел - сбрасываем и отсчитываем от последнего ping
// |                  |           |
// |           10s    |           |
// |<--------->|      |           |
// | writeWait | не относится напрямую к пингпонгу, он на случай если подключение не вывозит (слабое интернет соединение у клиента)

// улучшатор http -> websocket
var Upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	// фикс для CORS: разрешаем подключение с любого источника. 
	// в продакшене лучше ограничить список доверенных источников.
	CheckOrigin: func(r *http.Request) bool { return true }, 
}

type Client struct {
	hub        *Hub
	conn       *websocket.Conn
	send       chan []byte 	   // канал для пуша уведомлений, которые приходят из хаба
	userID     string
}

func NewClient(hub *Hub, conn *websocket.Conn, userID string) *Client {
	return &Client{
		hub:        hub,
		conn:       conn,
		send:       make(chan []byte, 256),
		userID:     userID,
	}
}

// readPump читает сообщения от клиента, чтобы поддерживать соединение и обрабатывать pong
func (c *Client) ReadPump() {
	// закрываем соединение и отписываемся от хаба при выходе из функции
	defer func() {
		select {
		case c.hub.unregister <- c:
		default:
			slog.Error("Failed to signal unregister: hub channel full", "user_id", c.userID)
		}
		c.conn.Close()
	}()

	c.conn.SetReadLimit(4096)
	c.conn.SetReadDeadline(time.Now().Add(pongWait)) // время на ожидание pong от клиента (чуть больше чем период ping)
	
	// SetPongHandler продливает время ожидания, при получении pong от клиента
	c.conn.SetPongHandler(func(string) error {
		c.conn.SetReadDeadline(time.Now().Add(pongWait))
		return nil
	})

	// читаем сообщения от клиента в бесконечном цикле
	for {
		_, _, err := c.conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseAbnormalClosure) {
				slog.Warn("WebSocket read error", "user_id", c.userID, "err", err)
			}
			break
		}
	}
}

// writePump отправляет сообщения из хаба клиенту
// периодически отправляет ping, чтобы убедиться, что соединение живое
func (c *Client) WritePump() {
	// таймер
	ticker := time.NewTicker(pingPeriod)

	// закрываем соединение и останавливаем таймер при выходе из функции
	defer func() {
		ticker.Stop()
		c.conn.Close()
	}()

	for {
		select {
		case message, ok := <-c.send:
			c.conn.SetWriteDeadline(time.Now().Add(writeWait)) // если таймаут - подключение не вывозит, все следующие записи будут возвращать err

			if !ok {
				// хаб закрыл канал, значит соединение нужно закрыть через CloseMessage
				c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}

			// пишем сообщение в сокет
			if err := c.conn.WriteMessage(websocket.TextMessage, message); err != nil {
				slog.Warn("WebSocket write error", "user_id", c.userID, "err", err)
				return
			}

			slog.Info("Notification pushed to client");

		case <-ticker.C:
			c.conn.SetWriteDeadline(time.Now().Add(writeWait))

			// отпраляем ping клиенту
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				slog.Warn("WebSocket ping error", "user_id", c.userID, "err", err)
				return
			}
		}
	}
}