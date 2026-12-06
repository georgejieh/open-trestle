using Microsoft.AspNetCore.Mvc;

namespace Shop.Api
{
    [ApiController]
    [Route("api/[controller]")]
    public class OrdersController : ControllerBase
    {
        [HttpGet("{id}")]
        public IActionResult Get(int id) => Ok(id);

        [HttpPost]
        public IActionResult Create() => Ok();

        [HttpDelete(Routes.Order)]
        public IActionResult Delete(int id) => NoContent();

        [Obsolete("use Create")]
        public IActionResult Old() => Ok();
    }
}
